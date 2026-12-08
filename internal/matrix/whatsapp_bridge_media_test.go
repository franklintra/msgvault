package matrix

import (
	"database/sql"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/msgvault/internal/attachmentpolicy"
	"go.kenn.io/msgvault/internal/store"
	"go.kenn.io/msgvault/internal/testutil"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event"
	"maunium.net/go/mautrix/id"
)

func TestWhatsAppMediaType(t *testing.T) {
	tests := []struct {
		name      string
		content   event.MessageEventContent
		eventType event.Type
		want      string
	}{
		{name: "photo", content: event.MessageEventContent{MsgType: event.MsgImage}, eventType: event.EventMessage, want: "image"},
		{name: "video", content: event.MessageEventContent{MsgType: event.MsgVideo}, eventType: event.EventMessage, want: "video"},
		{name: "gif", content: event.MessageEventContent{MsgType: event.MsgVideo, Info: &event.FileInfo{MauGIF: true}}, eventType: event.EventMessage, want: "gif"},
		{name: "audio", content: event.MessageEventContent{MsgType: event.MsgAudio}, eventType: event.EventMessage, want: "audio"},
		{name: "voice note", content: event.MessageEventContent{MsgType: event.MsgAudio, MSC3245Voice: &event.MSC3245Voice{}}, eventType: event.EventMessage, want: "voice_note"},
		{name: "document", content: event.MessageEventContent{MsgType: event.MsgFile}, eventType: event.EventMessage, want: "document"},
		{name: "sticker", content: event.MessageEventContent{MsgType: event.MsgImage}, eventType: event.EventSticker, want: "sticker"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, whatsAppMediaType(&tt.content, tt.eventType))
		})
	}
}

type bridgeMediaRow struct {
	mediaType, state, reason, hash, filename, mime, path string
	size, width, duration                                int64
	metadata                                             string
}

func readBridgeMediaRow(t *testing.T, st *store.Store, sourceID int64, waID string) bridgeMediaRow {
	t.Helper()
	var r bridgeMediaRow
	require.NoError(t, st.DB().QueryRow(`
		SELECT COALESCE(a.media_type, ''), COALESCE(a.attachment_state, ''), COALESCE(a.attachment_skip_reason, ''),
		       COALESCE(a.content_hash, ''), COALESCE(a.filename, ''), COALESCE(a.mime_type, ''), a.storage_path,
		       COALESCE(a.size, 0), COALESCE(a.width, 0), COALESCE(a.duration_ms, 0), COALESCE(CAST(a.attachment_metadata AS TEXT), '')
		FROM attachments a JOIN messages m ON m.id = a.message_id
		WHERE m.source_id = ? AND m.source_message_id = ?`, sourceID, waID).Scan(
		&r.mediaType, &r.state, &r.reason, &r.hash, &r.filename, &r.mime, &r.path, &r.size, &r.width, &r.duration, &r.metadata))
	return r
}

func TestImportWhatsAppBridgeRecordsMedia(t *testing.T) {
	assert := assert.New(t)
	require := require.New(t)
	const me = "@me:example.org"
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)

	f := newBridgeFixture(t)
	f.exec(t, `INSERT INTO user_login VALUES ('whatsapp', ?, '33600000001')`, me)
	f.exec(t, `INSERT INTO whatsmeow_lid_map VALUES ('222', '33611111111')`)
	f.exec(t, `INSERT INTO portal VALUES ('whatsapp', '222@lid', '33600000001', '!dm:example.org', 'Alice')`)
	waIDs := []string{"WA-DOC", "WA-PHOTO", "WA-VOICE", "WA-STICKER", "WA-GONE", "WA-BIG", "WA-OLD-DOC"}
	for i, waID := range waIDs {
		f.message(t, "222@lid", "33600000001", "222@lid", waID, "$"+waID, now.Add(time.Duration(i-10)*time.Minute), 0)
	}
	events := map[string]string{
		"$WA-DOC":     `{"msgtype":"m.file","body":"contract.pdf","filename":"contract.pdf","url":"mxc://example.org/doc","info":{"mimetype":"application/pdf","size":9}}`,
		"$WA-PHOTO":   `{"msgtype":"m.image","body":"look","filename":"IMG_1.jpg","url":"mxc://example.org/photo","info":{"mimetype":"image/jpeg","size":2048,"w":800,"h":600}}`,
		"$WA-VOICE":   `{"msgtype":"m.audio","body":"voice.ogg","url":"mxc://example.org/voice","info":{"mimetype":"audio/ogg","size":300,"duration":4200},"org.matrix.msc3245.voice":{}}`,
		"$WA-GONE":    `{"msgtype":"m.file","body":"old.xlsx","filename":"old.xlsx","url":"mxc://example.org/gone","info":{"mimetype":"application/vnd.ms-excel","size":10}}`,
		"$WA-BIG":     `{"msgtype":"m.file","body":"huge.zip","filename":"huge.zip","url":"mxc://example.org/huge","info":{"mimetype":"application/zip","size":5242880}}`,
		"$WA-OLD-DOC": `{"msgtype":"m.file","body":"notes.txt","filename":"notes.txt","url":"mxc://example.org/notes","info":{"mimetype":"text/plain","size":5}}`,
	}
	var mu sync.Mutex
	downloads := map[string]int{}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_matrix/client/v3/rooms/{room}/event/{event}", func(w http.ResponseWriter, r *http.Request) {
		eventID := r.PathValue("event")
		if eventID == "$WA-STICKER" {
			_, _ = w.Write([]byte(`{"type":"m.sticker","event_id":"$WA-STICKER","room_id":"!dm:example.org","sender":"@whatsapp_lid-222:example.org","origin_server_ts":1,"content":{"body":"sticker","url":"mxc://example.org/sticker","info":{"mimetype":"image/webp","size":100}}}`))
			return
		}
		content, ok := events[eventID]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"no event"}`))
			return
		}
		_, _ = w.Write([]byte(`{"type":"m.room.message","event_id":"` + eventID + `","room_id":"!dm:example.org","sender":"@whatsapp_lid-222:example.org","origin_server_ts":1,"content":` + content + `}`))
	})
	files := map[string]string{"doc": "%PDF-1.7\n", "notes": "notes", "photo": "jpeg-bytes"}
	mux.HandleFunc("GET /_matrix/client/v1/media/download/example.org/{media}", func(w http.ResponseWriter, r *http.Request) {
		media := r.PathValue("media")
		mu.Lock()
		downloads[media]++
		mu.Unlock()
		body, ok := files[media]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"errcode":"M_NOT_FOUND","error":"media not found"}`))
			return
		}
		_, _ = w.Write([]byte(body))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	client, err := mautrix.NewClient(server.URL, id.UserID(me), "token")
	require.NoError(err)

	st := testutil.NewTestStore(t)
	source, err := st.GetOrCreateSource(whatsAppSourceType, "+33600000001")
	require.NoError(err)
	// An earlier version archived WA-OLD-DOC as text only, with its event.
	conv, err := st.EnsureConversationWithTypeContext(t.Context(), source.ID, "33611111111@s.whatsapp.net", "direct_chat", "")
	require.NoError(err)
	var oldEvent event.Event
	require.NoError(json.Unmarshal([]byte(`{"type":"m.room.message","event_id":"$WA-OLD-DOC","room_id":"!dm:example.org","sender":"@whatsapp_lid-222:example.org","origin_server_ts":1,"content":`+events["$WA-OLD-DOC"]+`}`), &oldEvent))
	oldRaw, err := json.Marshal(whatsAppBridgeRaw{ChatJID: "222@lid", SenderJID: "222@lid", MessageID: "WA-OLD-DOC", Event: &oldEvent})
	require.NoError(err)
	_, err = st.PersistMessageContext(t.Context(), &store.MessagePersistData{
		Message: &store.Message{
			ConversationID: conv, SourceID: source.ID, SourceMessageID: "WA-OLD-DOC", MessageType: "whatsapp",
			SentAt: sql.NullTime{Time: now.Add(-4 * time.Minute), Valid: true},
		},
		BodyText: sql.NullString{String: "[file: notes.txt]", Valid: true}, RawMIME: oldRaw, RawFormat: whatsAppBridgeRawFormat,
	})
	require.NoError(err)

	bridge, err := OpenWhatsAppBridge(t.Context(), f.path)
	require.NoError(err)
	defer func() { _ = bridge.Close() }()
	attachmentsDir := t.TempDir()
	opts := WhatsAppBridgeOptions{
		UserID: me, now: func() time.Time { return now }, AttachmentsDir: attachmentsDir,
		MediaPolicy: attachmentpolicy.Policy{MaxBytes: 1 << 20, MediaTypes: []string{"document"}},
	}
	sum, err := ImportWhatsAppBridge(t.Context(), st, &Runtime{Client: client}, bridge, opts)
	require.NoError(err)
	assert.Equal(int64(2), sum.AttachmentsDownloaded, "the new document and the backfilled one")

	doc := readBridgeMediaRow(t, st, source.ID, "WA-DOC")
	assert.Equal("document", doc.mediaType)
	assert.Equal(string(attachmentpolicy.StateStored), doc.state)
	assert.Equal("contract.pdf", doc.filename)
	assert.Equal("application/pdf", doc.mime)
	assert.Equal(int64(9), doc.size)
	require.NotEmpty(doc.hash)
	stored, err := os.ReadFile(filepath.Join(attachmentsDir, doc.path))
	require.NoError(err)
	assert.Equal("%PDF-1.7\n", string(stored))

	photo := readBridgeMediaRow(t, st, source.ID, "WA-PHOTO")
	assert.Equal("image", photo.mediaType)
	assert.Equal(string(attachmentpolicy.StateSkipped), photo.state, "photos stay rows without bytes")
	assert.Equal(string(attachmentpolicy.SkipMediaType), photo.reason)
	assert.Empty(photo.hash)
	assert.Equal("matrix:mxc://example.org/photo", photo.path, "a hashless row keeps the Matrix locator")
	assert.Equal(int64(800), photo.width)

	voice := readBridgeMediaRow(t, st, source.ID, "WA-VOICE")
	assert.Equal("voice_note", voice.mediaType)
	assert.Equal(int64(4200), voice.duration)
	assert.Equal(string(attachmentpolicy.SkipMediaType), voice.reason)
	assert.Equal("sticker", readBridgeMediaRow(t, st, source.ID, "WA-STICKER").mediaType)

	gone := readBridgeMediaRow(t, st, source.ID, "WA-GONE")
	assert.Equal(string(attachmentpolicy.StateUnavailable), gone.state, "media the homeserver lost is terminal")
	assert.Equal(string(attachmentpolicy.SkipSourceUnavailable), gone.reason)
	big := readBridgeMediaRow(t, st, source.ID, "WA-BIG")
	assert.Equal(string(attachmentpolicy.StateSkipped), big.state)
	assert.Equal(string(attachmentpolicy.SkipSizeCap), big.reason)

	old := readBridgeMediaRow(t, st, source.ID, "WA-OLD-DOC")
	assert.Equal(string(attachmentpolicy.StateStored), old.state, "an archived message gets its media on the next run")
	assert.Equal(1, downloads["notes"])
	assert.Zero(downloads["photo"], "no photo bytes are fetched")

	// Link the photo to an external copy, then allow photos: the row gets its
	// bytes and keeps the link. A full run never asks for the lost file again.
	var photoID int64
	require.NoError(st.DB().QueryRow(`SELECT a.id FROM attachments a JOIN messages m ON m.id = a.message_id WHERE m.source_message_id = 'WA-PHOTO'`).Scan(&photoID))
	require.NoError(st.SetAttachmentExternalLinkContext(t.Context(), photoID, store.AttachmentExternalLink{URL: "https://photos.example.org/asset/1", Provider: "immich"}, "", ""))
	opts.Full = true
	opts.MediaPolicy.MediaTypes = []string{"document", "image"}
	_, err = ImportWhatsAppBridge(t.Context(), st, &Runtime{Client: client}, bridge, opts)
	require.NoError(err)
	photo = readBridgeMediaRow(t, st, source.ID, "WA-PHOTO")
	assert.Equal(string(attachmentpolicy.StateStored), photo.state)
	link := store.AttachmentExternalLinkFromMetadata(photo.metadata)
	require.NotNil(link, "media writes keep the external link")
	assert.Equal("https://photos.example.org/asset/1", link.URL)
	assert.Equal(1, downloads["gone"], "the unavailable file is requested once")
	assert.Equal(1, downloads["doc"], "stored bytes are not fetched again")
}
