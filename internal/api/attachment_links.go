package api

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"go.kenn.io/msgvault/internal/agentgrant"
	msgexport "go.kenn.io/msgvault/internal/export"
	"go.kenn.io/msgvault/internal/mediathumb"
	msgmime "go.kenn.io/msgvault/internal/mime"
	"go.kenn.io/msgvault/internal/store"
)

// AttachmentExternalLinkStore links attachments to copies held elsewhere.
type AttachmentExternalLinkStore interface {
	AttachmentLinkTargetContext(ctx context.Context, attachmentID int64) (store.AttachmentLinkTarget, error)
	SetAttachmentExternalLinkContext(ctx context.Context, attachmentID int64, link store.AttachmentExternalLink, thumbnailHash, thumbnailPath string) error
	AttachmentThumbnailContext(ctx context.Context, attachmentID int64) (hash, path string, err error)
}

// AttachmentExternalLinkRequest links one attachment to a copy of its media
// held by another system.
type AttachmentExternalLinkRequest struct {
	URL        string `json:"url" doc:"HTTP or HTTPS address that opens the copy, at most 2048 characters"`
	Provider   string `json:"provider,omitempty" doc:"Lowercase name of the system that holds the copy, such as immich (letters, digits, dot, dash, underscore; at most 64)"`
	ExternalID string `json:"external_id,omitempty" doc:"The copy's ID in that system, at most 256 characters"`
	Thumbnail  []byte `json:"thumbnail,omitempty" doc:"Optional JPEG, PNG, GIF or WebP image, base64-encoded. msgvault stores it as a JPEG of at most 400 pixels and 40 KiB. Omit it to keep the current thumbnail."`
}

// AttachmentExternalLinkResponse is the link as stored.
type AttachmentExternalLinkResponse struct {
	AttachmentID  int64     `json:"attachment_id"`
	URL           string    `json:"url"`
	Provider      string    `json:"provider,omitempty"`
	ExternalID    string    `json:"external_id,omitempty"`
	LinkedAt      time.Time `json:"linked_at"`
	ThumbnailHash string    `json:"thumbnail_hash,omitempty" doc:"SHA-256 of the stored thumbnail JPEG"`
}

const attachmentExternalLinkPathSuffix = "/external-link"

var externalLinkProviderPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,63}$`)

func isAttachmentExternalLinkPath(path string) bool {
	return strings.HasPrefix(path, "/api/v1/attachments/") && strings.HasSuffix(path, attachmentExternalLinkPathSuffix)
}

func registerAttachmentLinkRoutes(api huma.API) {
	op := rawAPIV1Operation("linkAttachmentExternal", http.MethodPut, "/attachments/{id}/external-link",
		"Link an attachment to a copy held in another system")
	op.Description = "Records the URL that opens a copy of the attachment's media elsewhere, such as a photo library, " +
		"and an optional thumbnail. Owner credentials or an agent grant with attachment.link on the attachment's source are required."
	op.Parameters = []*huma.Param{param("id", "path", huma.TypeInteger, "Attachment ID", true)}
	op.RequestBody = jsonRequestBodyFor[AttachmentExternalLinkRequest](api)
	op.Responses = jsonResponsesFor[AttachmentExternalLinkResponse](api)
	addErrorResponses(api, op.Responses, http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden,
		http.StatusNotFound, http.StatusUnprocessableEntity, http.StatusServiceUnavailable)
	registerRawHumaRoute(api, op, withServer((*Server).handleLinkAttachmentExternal))

	registerAPIV1RawHumaBinaryRoute(api, "getAttachmentThumbnail", http.MethodGet, "/attachments/{id}/thumbnail",
		"Download an attachment's stored thumbnail", "image/jpeg", withServer((*Server).handleGetAttachmentThumbnail),
		http.StatusBadRequest, http.StatusUnauthorized, http.StatusNotFound, http.StatusInternalServerError, http.StatusServiceUnavailable)
}

func parseAttachmentID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, http.StatusBadRequest, "invalid_id", "Attachment ID must be a positive integer")
		return 0, false
	}
	return id, true
}

func validateExternalLink(req *AttachmentExternalLinkRequest) string {
	req.URL = strings.TrimSpace(req.URL)
	parsed, err := url.Parse(req.URL)
	if req.URL == "" || len(req.URL) > 2048 || err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "url must be an absolute http or https URL of at most 2048 characters"
	}
	if req.Provider != "" && !externalLinkProviderPattern.MatchString(req.Provider) {
		return "provider must be lowercase letters, digits, dot, dash or underscore, at most 64 characters"
	}
	if len(req.ExternalID) > 256 {
		return "external_id must be at most 256 characters"
	}
	return ""
}

func (s *Server) handleLinkAttachmentExternal(w http.ResponseWriter, r *http.Request) {
	id, ok := parseAttachmentID(w, r)
	if !ok {
		return
	}
	backend, ok := s.store.(AttachmentExternalLinkStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "links_unavailable", "Attachment links are unavailable")
		return
	}
	auth := s.requestAuthentication(r)
	delegated := auth.Mode == AuthModeDelegated
	if !delegated && !s.apiRequestAuthorized(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Owner authorization is required")
		return
	}
	target, err := backend.AttachmentLinkTargetContext(r.Context(), id)
	if errors.Is(err, store.ErrAttachmentNotFound) {
		writeError(w, http.StatusNotFound, "not_found", "Attachment not found")
		return
	}
	if err != nil {
		s.logger.Error("failed to read attachment link target", "id", id, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Failed to read attachment")
		return
	}
	if delegated && (auth.Grant == nil || !auth.Grant.Allows(agentgrant.PermissionAttachmentLink,
		agentgrant.SourceRef{Type: target.SourceType, Identifier: target.SourceIdentifier})) {
		// A grant without this source learns nothing about the attachment.
		writeError(w, http.StatusForbidden, "permission_denied", "Agent grant requires attachment.link on the attachment's source")
		return
	}
	var req AttachmentExternalLinkRequest
	if !decodeEntityRequest(w, r, &req, "attachment link") {
		return
	}
	if problem := validateExternalLink(&req); problem != "" {
		writeError(w, http.StatusBadRequest, "invalid_link", problem)
		return
	}
	thumbnailHash, thumbnailPath, err := backend.AttachmentThumbnailContext(r.Context(), id)
	if err != nil {
		s.logger.Error("failed to read attachment thumbnail", "id", id, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Failed to read attachment")
		return
	}
	if len(req.Thumbnail) > 0 {
		jpeg, err := mediathumb.Normalize(req.Thumbnail)
		if err != nil {
			writeError(w, http.StatusUnprocessableEntity, "invalid_thumbnail", err.Error())
			return
		}
		attachmentsDir := s.cfg.AttachmentsDir()
		if attachmentsDir == "" {
			writeError(w, http.StatusServiceUnavailable, "storage_unavailable", "Attachment storage is not configured")
			return
		}
		blob := &msgmime.Attachment{ContentType: "image/jpeg", Content: jpeg}
		thumbnailPath, err = msgexport.StoreAttachmentFile(attachmentsDir, blob)
		if err != nil {
			s.logger.Error("failed to store attachment thumbnail", "id", id, "error", err)
			writeError(w, http.StatusInternalServerError, "internal_error", "Failed to store thumbnail")
			return
		}
		thumbnailHash = blob.ContentHash
	}
	link := store.AttachmentExternalLink{
		URL: req.URL, Provider: req.Provider, ExternalID: req.ExternalID, LinkedAt: time.Now().UTC().Truncate(time.Second),
	}
	if err := backend.SetAttachmentExternalLinkContext(r.Context(), id, link, thumbnailHash, thumbnailPath); err != nil {
		if errors.Is(err, store.ErrAttachmentNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "Attachment not found")
			return
		}
		s.logger.Error("failed to link attachment", "id", id, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Failed to link attachment")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, AttachmentExternalLinkResponse{
		AttachmentID: id, URL: link.URL, Provider: link.Provider, ExternalID: link.ExternalID,
		LinkedAt: link.LinkedAt, ThumbnailHash: thumbnailHash,
	})
}

func (s *Server) handleGetAttachmentThumbnail(w http.ResponseWriter, r *http.Request) {
	if !s.apiRequestAuthorized(r) {
		writeError(w, http.StatusUnauthorized, "unauthorized", "Owner authorization is required")
		return
	}
	id, ok := parseAttachmentID(w, r)
	if !ok {
		return
	}
	backend, ok := s.store.(AttachmentExternalLinkStore)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "links_unavailable", "Attachment thumbnails are unavailable")
		return
	}
	hash, path, err := backend.AttachmentThumbnailContext(r.Context(), id)
	if errors.Is(err, store.ErrAttachmentNotFound) || (err == nil && hash == "") {
		writeError(w, http.StatusNotFound, "not_found", "Thumbnail not found")
		return
	}
	if err != nil {
		s.logger.Error("failed to read attachment thumbnail", "id", id, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Failed to read thumbnail")
		return
	}
	var content io.ReadCloser
	var length int64
	if s.blobStore != nil {
		content, length, err = s.blobStore.OpenStream(store.WithoutReadSnapshotContext(r.Context()), hash)
	}
	if s.blobStore == nil || errors.Is(err, os.ErrNotExist) {
		content, length, err = openLooseAttachmentContent(s.cfg.AttachmentsDir(), hash, path)
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeError(w, http.StatusNotFound, "not_found", "Thumbnail not found")
			return
		}
		s.logger.Error("failed to open attachment thumbnail", "id", id, "error", err)
		writeError(w, http.StatusInternalServerError, "internal_error", "Failed to open thumbnail")
		return
	}
	defer func() { _ = content.Close() }()
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.FormatInt(length, 10))
	w.Header().Set("Cache-Control", "private, max-age=86400")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if _, err := io.Copy(w, content); err != nil {
		s.logger.Error("failed to stream attachment thumbnail", "id", id, "error", err)
	}
}
