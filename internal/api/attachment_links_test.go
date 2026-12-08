package api

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/msgvault/internal/agentgrant"
	"go.kenn.io/msgvault/internal/apiprotocol"
	"go.kenn.io/msgvault/internal/attachmentpolicy"
	"go.kenn.io/msgvault/internal/config"
	"go.kenn.io/msgvault/internal/query"
	"go.kenn.io/msgvault/internal/store"
	"go.kenn.io/msgvault/internal/testutil"
)

func linkTestAttachment(t *testing.T, st *store.Store, identifier string) (*store.Source, int64) {
	t.Helper()
	source, messageID, err := testutil.CreateIndexedSourceMessage(t.Context(), st, identifier, "wa-"+identifier, "photo", "")
	require.NoError(t, err)
	require.NoError(t, st.UpsertAttachmentRecord(t.Context(), messageID, store.AttachmentWrite{
		Filename: "IMG_1.jpg", MIMEType: "image/jpeg", StoragePath: "matrix:mxc://example.org/" + identifier,
		SourceAttachmentID: "matrix:mxc://example.org/" + identifier, MediaType: "image",
		State: attachmentpolicy.StateSkipped, SkipReason: attachmentpolicy.SkipMediaType,
	}))
	var attachmentID int64
	require.NoError(t, st.DB().QueryRow(`SELECT id FROM attachments WHERE message_id = ?`, messageID).Scan(&attachmentID))
	return source, attachmentID
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 900, 600))
	for y := range 600 {
		for x := range 900 {
			img.Set(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 60, A: 255})
		}
	}
	var out bytes.Buffer
	require.NoError(t, png.Encode(&out, img))
	return out.Bytes()
}

func TestLinkAttachmentExternal(t *testing.T) {
	st := testutil.NewTestStore(t)
	source, attachmentID := linkTestAttachment(t, st, "linked@example.test")
	_, otherAttachmentID := linkTestAttachment(t, st, "other@example.test")
	cfg := &config.Config{HomeDir: t.TempDir(), Data: config.DataConfig{DataDir: t.TempDir()}, Server: config.ServerConfig{APIKey: "owner-key", AgentAccess: true}}
	srv := NewServerWithOptions(ServerOptions{Config: cfg, Store: st, Engine: query.NewEngine(st.DB(), st.IsPostgreSQL()), Logger: testLogger()})
	// Cleanup runs after t.Context() is canceled.
	t.Cleanup(func() { require.NoError(t, srv.Shutdown(context.WithoutCancel(t.Context()))) })
	scope := []agentgrant.SourceRef{{ID: source.ID, Type: source.SourceType, Identifier: source.Identifier}}
	_, linker, _, err := srv.agentGrants.Issue("linker", []agentgrant.Permission{agentgrant.PermissionAttachmentLink}, scope, time.Time{})
	require.NoError(t, err)
	_, reader, _, err := srv.agentGrants.Issue("reader", []agentgrant.Permission{agentgrant.PermissionAttachmentRead}, scope, time.Time{})
	require.NoError(t, err)

	put := func(t *testing.T, id int64, header, credential string, body any) *httptest.ResponseRecorder {
		t.Helper()
		encoded, err := json.Marshal(body)
		require.NoError(t, err)
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPut, fmt.Sprintf("/api/v1/attachments/%d/external-link", id), bytes.NewReader(encoded))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(header, credential)
		w := httptest.NewRecorder()
		srv.Router().ServeHTTP(w, req)
		return w
	}
	link := map[string]any{"url": "https://photos.example.org/photos/asset-1", "provider": "immich", "external_id": "asset-1"}

	t.Run("owner links with a thumbnail", func(t *testing.T) {
		body := map[string]any{"url": link["url"], "provider": "immich", "external_id": "asset-1", "thumbnail": testPNG(t)}
		w := put(t, attachmentID, "X-Api-Key", "owner-key", body)
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		var response AttachmentExternalLinkResponse
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &response))
		assert.Equal(t, attachmentID, response.AttachmentID)
		assert.Equal(t, "immich", response.Provider)
		require.Len(t, response.ThumbnailHash, 64)

		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, fmt.Sprintf("/api/v1/attachments/%d/thumbnail", attachmentID), nil)
		req.Header.Set("X-Api-Key", "owner-key")
		got := httptest.NewRecorder()
		srv.Router().ServeHTTP(got, req)
		require.Equal(t, http.StatusOK, got.Code, got.Body.String())
		assert.Equal(t, "image/jpeg", got.Header().Get("Content-Type"))
		thumbnail, err := jpeg.Decode(got.Body)
		require.NoError(t, err)
		assert.Equal(t, 400, thumbnail.Bounds().Dx())

		message, err := st.GetMessageContext(t.Context(), mustAttachmentMessage(t, st, attachmentID))
		require.NoError(t, err)
		require.Len(t, message.Attachments, 1)
		assert.Equal(t, "https://photos.example.org/photos/asset-1", message.Attachments[0].ExternalURL)
		assert.True(t, message.Attachments[0].HasThumbnail)
	})

	t.Run("relinking without a thumbnail keeps it", func(t *testing.T) {
		before, _, err := st.AttachmentThumbnailContext(t.Context(), attachmentID)
		require.NoError(t, err)
		w := put(t, attachmentID, apiprotocol.AgentTokenHeader, linker, map[string]any{"url": "https://photos.example.org/photos/asset-2"})
		require.Equal(t, http.StatusOK, w.Code, w.Body.String())
		after, _, err := st.AttachmentThumbnailContext(t.Context(), attachmentID)
		require.NoError(t, err)
		assert.Equal(t, before, after)
	})

	for _, tc := range []struct {
		name, header, credential string
		id                       int64
		body                     any
		want                     int
	}{
		{name: "grant for another source is refused", header: apiprotocol.AgentTokenHeader, credential: linker, id: otherAttachmentID, body: link, want: http.StatusForbidden},
		{name: "grant without attachment.link is refused", header: apiprotocol.AgentTokenHeader, credential: reader, id: attachmentID, body: link, want: http.StatusForbidden},
		{name: "missing credentials are refused", header: "X-Api-Key", credential: "wrong", id: attachmentID, body: link, want: http.StatusUnauthorized},
		{name: "relative URL is rejected", header: "X-Api-Key", credential: "owner-key", id: attachmentID, body: map[string]any{"url": "/photos/1"}, want: http.StatusBadRequest},
		{name: "script URL is rejected", header: "X-Api-Key", credential: "owner-key", id: attachmentID, body: map[string]any{"url": "javascript:alert(1)"}, want: http.StatusBadRequest},
		{name: "a thumbnail that is no image is rejected", header: "X-Api-Key", credential: "owner-key", id: attachmentID, body: map[string]any{"url": link["url"], "thumbnail": []byte("%PDF")}, want: http.StatusUnprocessableEntity},
		{name: "unknown attachment", header: "X-Api-Key", credential: "owner-key", id: otherAttachmentID + 100, body: link, want: http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := put(t, tc.id, tc.header, tc.credential, tc.body)
			assert.Equal(t, tc.want, w.Code, w.Body.String())
		})
	}
	var otherMetadata string
	require.NoError(t, st.DB().QueryRow(`SELECT COALESCE(CAST(attachment_metadata AS TEXT), '') FROM attachments WHERE id = ?`, otherAttachmentID).Scan(&otherMetadata))
	assert.Nil(t, store.AttachmentExternalLinkFromMetadata(otherMetadata), "a refused request writes nothing")
}

func mustAttachmentMessage(t *testing.T, st *store.Store, attachmentID int64) int64 {
	t.Helper()
	target, err := st.AttachmentLinkTargetContext(t.Context(), attachmentID)
	require.NoError(t, err)
	return target.MessageID
}
