package store_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/msgvault/internal/attachmentpolicy"
	"go.kenn.io/msgvault/internal/store"
	"go.kenn.io/msgvault/internal/testutil"
)

func TestSetAttachmentExternalLinkKeepsMetadataAndShowsInReads(t *testing.T) {
	assertions := assert.New(t)
	requirements := require.New(t)
	st := testutil.NewTestStore(t)
	source, err := st.GetOrCreateSource("whatsapp", "+15550000001")
	requirements.NoError(err)
	conversationID, err := st.EnsureConversation(t.Context(), source.ID, "15550000002@s.whatsapp.net", "")
	requirements.NoError(err)
	messageID := insertStoreTestMessage(t, st, source.ID, conversationID, "external-link-message")
	requirements.NoError(st.UpsertAttachmentRecord(t.Context(), messageID, store.AttachmentWrite{
		Filename: "IMG_1.jpg", MIMEType: "image/jpeg", StoragePath: "matrix:mxc://example.org/photo",
		SourceAttachmentID: "matrix:mxc://example.org/photo", MediaType: "image",
		Metadata: `{"matrix_media_input":"sha256:v1:abc"}`,
		State:    attachmentpolicy.StateSkipped, SkipReason: attachmentpolicy.SkipMediaType,
	}))
	var attachmentID int64
	requirements.NoError(st.DB().QueryRow(`SELECT id FROM attachments WHERE message_id = ?`, messageID).Scan(&attachmentID))

	target, err := st.AttachmentLinkTargetContext(t.Context(), attachmentID)
	requirements.NoError(err)
	assertions.Equal(store.AttachmentLinkTarget{
		AttachmentID: attachmentID, MessageID: messageID, SourceID: source.ID,
		SourceType: "whatsapp", SourceIdentifier: "+15550000001",
	}, target)

	hash := strings.Repeat("b", 64)
	link := store.AttachmentExternalLink{
		URL: "https://photos.example.org/photos/asset-1", Provider: "immich", ExternalID: "asset-1",
		LinkedAt: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC),
	}
	requirements.NoError(st.SetAttachmentExternalLinkContext(t.Context(), attachmentID, link, hash, "bb/"+hash))

	var metadata string
	requirements.NoError(st.DB().QueryRow(`SELECT CAST(attachment_metadata AS TEXT) FROM attachments WHERE id = ?`, attachmentID).Scan(&metadata))
	assertions.Contains(metadata, `"matrix_media_input":"sha256:v1:abc"`, "importer metadata stays")
	assertions.Equal(&link, store.AttachmentExternalLinkFromMetadata(metadata))
	thumbHash, thumbPath, err := st.AttachmentThumbnailContext(t.Context(), attachmentID)
	requirements.NoError(err)
	assertions.Equal(hash, thumbHash)
	assertions.Equal("bb/"+hash, thumbPath)

	message, err := st.GetMessageContext(t.Context(), messageID)
	requirements.NoError(err)
	requirements.Len(message.Attachments, 1)
	got := message.Attachments[0]
	assertions.Equal("image", got.MediaType)
	assertions.Equal("skipped", got.State)
	assertions.Equal(link.URL, got.ExternalURL)
	assertions.True(got.HasThumbnail)
	assertions.Empty(got.ContentHash, "a placeholder has no downloadable bytes")

	window, err := st.GetConversationWindowContext(t.Context(), conversationID, messageID, 5, 5, nil, nil)
	requirements.NoError(err)
	requirements.Len(window.Messages, 1)
	requirements.Len(window.Messages[0].Attachments, 1)
	assertions.Equal(link.URL, window.Messages[0].Attachments[0].ExternalURL)
	assertions.True(window.Messages[0].Attachments[0].HasThumbnail)

	_, err = st.AttachmentLinkTargetContext(t.Context(), attachmentID+100)
	assertions.ErrorIs(err, store.ErrAttachmentNotFound)
	assertions.ErrorIs(st.SetAttachmentExternalLinkContext(t.Context(), attachmentID+100, link, "", ""), store.ErrAttachmentNotFound)
}
