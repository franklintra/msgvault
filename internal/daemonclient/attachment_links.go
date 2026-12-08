package daemonclient

import (
	"context"
	"encoding/base64"
	"errors"
	"time"

	apiclient "go.kenn.io/msgvault/pkg/client"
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
		encoded := base64.StdEncoding.EncodeToString(link.Thumbnail)
		body.Thumbnail = &encoded
	}
	resp, err := CLIResponseWithStatuses(c, []int{200}, func(client *apiclient.Client) (*generated.LinkAttachmentExternalResp, error) {
		return client.LinkAttachmentExternalWithResponse(ctx, &generated.LinkAttachmentExternalRequestOptions{
			PathParams: &generated.LinkAttachmentExternalPath{ID: int(id)},
			Body:       body,
		})
	})
	if err != nil {
		return nil, err
	}
	if resp.JSON200 == nil {
		return nil, errors.New("link attachment: response missing link")
	}
	stored := resp.JSON200
	return &AttachmentExternalLinkResult{
		AttachmentID: stored.AttachmentID, URL: stored.URL, Provider: stringValue(stored.Provider),
		ExternalID: stringValue(stored.ExternalID), LinkedAt: stored.LinkedAt, ThumbnailHash: stringValue(stored.ThumbnailHash),
	}, nil
}
