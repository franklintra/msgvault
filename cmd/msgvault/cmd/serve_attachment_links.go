package cmd

import (
	"context"

	"go.kenn.io/msgvault/internal/api"
	"go.kenn.io/msgvault/internal/store"
)

// The daemon serves the API through storeAPIAdapter, so the attachment link
// routes only work when the adapter forwards these store methods.
var _ api.AttachmentExternalLinkStore = (*storeAPIAdapter)(nil)

func (a *storeAPIAdapter) AttachmentLinkTargetContext(ctx context.Context, attachmentID int64) (store.AttachmentLinkTarget, error) {
	return a.store.AttachmentLinkTargetContext(a.invocationContext(ctx), attachmentID)
}

func (a *storeAPIAdapter) SetAttachmentExternalLinkContext(ctx context.Context, attachmentID int64, link store.AttachmentExternalLink, thumbnailHash, thumbnailPath string) error {
	return a.store.SetAttachmentExternalLinkContext(a.invocationContext(ctx), attachmentID, link, thumbnailHash, thumbnailPath)
}

func (a *storeAPIAdapter) AttachmentThumbnailContext(ctx context.Context, attachmentID int64) (hash, path string, err error) {
	return a.store.AttachmentThumbnailContext(a.invocationContext(ctx), attachmentID)
}
