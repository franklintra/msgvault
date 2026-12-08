package store

import (
	"context"
	"database/sql"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"time"
)

// AttachmentExternalLinkKey names the attachment_metadata member that holds
// an AttachmentExternalLink. Importers that rewrite attachment_metadata keep
// it; only the link API changes it.
const AttachmentExternalLinkKey = "external_link"

// ErrAttachmentNotFound reports an attachment ID with no row.
var ErrAttachmentNotFound = errors.New("attachment not found")

// AttachmentExternalLink ties an attachment to a copy of the same media held
// by another system, such as a photo library, so readers can open it there.
type AttachmentExternalLink struct {
	URL        string    `json:"url"`
	Provider   string    `json:"provider,omitempty"`
	ExternalID string    `json:"external_id,omitempty"`
	LinkedAt   time.Time `json:"linked_at,omitzero"`
}

// AttachmentLinkTarget identifies the source that owns an attachment, which
// decides whether a delegated caller may link it.
type AttachmentLinkTarget struct {
	AttachmentID     int64
	MessageID        int64
	SourceID         int64
	SourceType       string
	SourceIdentifier string
}

// AttachmentExternalLinkFromMetadata returns the link stored in an
// attachment_metadata document, or nil when it has none.
func AttachmentExternalLinkFromMetadata(metadata string) *AttachmentExternalLink {
	if metadata == "" {
		return nil
	}
	var document struct {
		Link *AttachmentExternalLink `json:"external_link"`
	}
	if json.Unmarshal([]byte(metadata), &document) != nil || document.Link == nil || document.Link.URL == "" {
		return nil
	}
	return document.Link
}

// AttachmentLinkTargetContext returns the source that owns attachmentID.
func (s *Store) AttachmentLinkTargetContext(ctx context.Context, attachmentID int64) (AttachmentLinkTarget, error) {
	target := AttachmentLinkTarget{AttachmentID: attachmentID}
	err := s.db.QueryRowContext(ctx, s.Rebind(`
		SELECT a.message_id, m.source_id, src.source_type, src.identifier
		FROM attachments a
		JOIN messages m ON m.id = a.message_id
		JOIN sources src ON src.id = m.source_id
		WHERE a.id = ?`), attachmentID).Scan(&target.MessageID, &target.SourceID, &target.SourceType, &target.SourceIdentifier)
	if errors.Is(err, sql.ErrNoRows) {
		return target, ErrAttachmentNotFound
	}
	if err != nil {
		return target, fmt.Errorf("read attachment %d source: %w", attachmentID, err)
	}
	return target, nil
}

// SetAttachmentExternalLinkContext records link in the attachment's metadata
// and points its thumbnail at a stored blob. Other metadata members stay.
func (s *Store) SetAttachmentExternalLinkContext(ctx context.Context, attachmentID int64, link AttachmentExternalLink, thumbnailHash, thumbnailPath string) error {
	if link.URL == "" {
		return errors.New("external link URL is required")
	}
	return s.withTxContext(ctx, func(tx *loggedTx) error {
		var metadata string
		err := tx.QueryRowContext(ctx, `SELECT COALESCE(CAST(attachment_metadata AS TEXT), '') FROM attachments WHERE id = ?`, attachmentID).Scan(&metadata)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrAttachmentNotFound
		}
		if err != nil {
			return fmt.Errorf("read attachment %d metadata: %w", attachmentID, err)
		}
		document := map[string]jsontext.Value{}
		if metadata != "" {
			if err := json.Unmarshal([]byte(metadata), &document); err != nil {
				return fmt.Errorf("attachment %d metadata is not a JSON object: %w", attachmentID, err)
			}
		}
		encodedLink, err := json.Marshal(link)
		if err != nil {
			return err
		}
		document[AttachmentExternalLinkKey] = encodedLink
		updated, err := json.Marshal(document, json.Deterministic(true))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, fmt.Sprintf(`
			UPDATE attachments SET attachment_metadata = %s, thumbnail_hash = ?, thumbnail_path = ?
			WHERE id = ?`, s.dialect.JSONBindExpr()),
			string(updated), nullIfEmpty(thumbnailHash), nullIfEmpty(thumbnailPath), attachmentID)
		if err != nil {
			return fmt.Errorf("link attachment %d: %w", attachmentID, err)
		}
		return nil
	})
}

// AttachmentThumbnailContext returns the stored thumbnail blob of an
// attachment, or empty strings when it has none.
func (s *Store) AttachmentThumbnailContext(ctx context.Context, attachmentID int64) (hash, path string, err error) {
	err = s.db.QueryRowContext(ctx, s.Rebind(`
		SELECT COALESCE(thumbnail_hash, ''), COALESCE(thumbnail_path, '') FROM attachments WHERE id = ?`),
		attachmentID).Scan(&hash, &path)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrAttachmentNotFound
	}
	if err != nil {
		return "", "", fmt.Errorf("read attachment %d thumbnail: %w", attachmentID, err)
	}
	return hash, path, nil
}
