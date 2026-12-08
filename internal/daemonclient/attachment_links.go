package daemonclient

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"time"

	"go.kenn.io/msgvault/pkg/client/generated"
)

// AttachmentExternalLink is a link request for one attachment.
type AttachmentExternalLink struct {
	URL        string
	Provider   string
	ExternalID string
	// Thumbnail is an optional image; the daemon stores a small JPEG of it.
	Thumbnail []byte
}

// AttachmentExternalLinkResult is the link the daemon stored.
type AttachmentExternalLinkResult struct {
	AttachmentID  int64     `json:"attachment_id"`
	URL           string    `json:"url"`
	Provider      string    `json:"provider,omitempty"`
	ExternalID    string    `json:"external_id,omitempty"`
	LinkedAt      time.Time `json:"linked_at"`
	ThumbnailHash string    `json:"thumbnail_hash,omitempty"`
}

// LinkAttachmentExternal links attachment id to a copy held in another system.
func (c *Client) LinkAttachmentExternal(ctx context.Context, id int64, link AttachmentExternalLink) (*AttachmentExternalLinkResult, error) {
	body := &generated.LinkAttachmentExternalBody{URL: link.URL, Provider: optionalString(link.Provider), ExternalID: optionalString(link.ExternalID)}
	if len(link.Thumbnail) > 0 {
		body.Thumbnail = &link.Thumbnail
	}
	resp, err := c.doGeneratedRequestWithHTTPClient(ctx, http.MethodPut, fmt.Sprintf("/api/v1/attachments/%d/external-link", id),
		&generated.LinkAttachmentExternalRequestOptions{Body: body}, c.httpClient, maxErrorBodyBytes)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("read attachment link: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("link attachment %d: %w", id, handleCLIErrorBody(resp.StatusCode, data))
	}
	var result AttachmentExternalLinkResult
	if err := json.Unmarshal(data, &result); err != nil {
		return nil, fmt.Errorf("decode attachment link: %w", err)
	}
	return &result, nil
}
