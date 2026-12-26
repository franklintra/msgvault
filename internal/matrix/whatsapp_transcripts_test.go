package matrix

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.kenn.io/msgvault/internal/store"
	"go.kenn.io/msgvault/internal/testutil"
	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/id"
)

func TestImportWhatsAppBridgeAppliesTranscripts(t *testing.T) {
	assert := assert.New(t)
	require := require.New(t)
	const me = "@me:example.org"
	now := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

	f := newBridgeFixture(t)
	f.exec(t, `INSERT INTO user_login VALUES ('whatsapp', ?, '33600000001')`, me)
	f.exec(t, `INSERT INTO whatsmeow_lid_map VALUES ('222', '33611111111')`)
	f.exec(t, `INSERT INTO portal VALUES ('whatsapp', '222@lid', '33600000001', '!dm:example.org', 'Alice')`)
	for i, waID := range []string{"VOICE-1", "VOICE-2", "TEXT-1"} {
		f.message(t, "222@lid", "33600000001", "222@lid", waID, "$"+waID, now.Add(time.Duration(i-10)*time.Minute), 0)
	}
	voice := `{"msgtype":"m.audio","body":"Voice message.ogg","url":"mxc://example.org/voice","info":{"mimetype":"audio/ogg","duration":4200},"org.matrix.msc3245.voice":{}}`
	events := map[string]string{"$VOICE-1": voice, "$VOICE-2": voice, "$TEXT-1": `{"msgtype":"m.text","body":"plain text"}`}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /_matrix/client/v3/rooms/{room}/event/{event}", func(w http.ResponseWriter, r *http.Request) {
		eventID := r.PathValue("event")
		_, _ = w.Write([]byte(`{"type":"m.room.message","event_id":"` + eventID + `","room_id":"!dm:example.org","sender":"@whatsapp_lid-222:example.org","origin_server_ts":1,"content":` + events[eventID] + `}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	client, err := mautrix.NewClient(server.URL, id.UserID(me), "token")
	require.NoError(err)

	st := testutil.NewTestStore(t)
	source, err := st.GetOrCreateSource(whatsAppSourceType, "+33600000001")
	require.NoError(err)
	// A voice note from before the bridge, stored by the Desktop importer.
	conv, err := st.EnsureConversationWithTypeContext(t.Context(), source.ID, "33611111111@s.whatsapp.net", "direct_chat", "")
	require.NoError(err)
	_, err = st.PersistMessageContext(t.Context(), &store.MessagePersistData{
		Message: &store.Message{
			ConversationID: conv, SourceID: source.ID, SourceMessageID: "VOICE-OLD", MessageType: "whatsapp",
			SentAt: sql.NullTime{Time: now.AddDate(-1, 0, 0), Valid: true},
		},
		BodyText: sql.NullString{String: "[audio]", Valid: true}, RawMIME: []byte(`{}`), RawFormat: "whatsapp_apple_json",
	})
	require.NoError(err)

	path := filepath.Join(t.TempDir(), "transcripts.db")
	bridge, err := OpenWhatsAppBridge(t.Context(), f.path)
	require.NoError(err)
	defer func() { _ = bridge.Close() }()
	opts := WhatsAppBridgeOptions{UserID: me, now: func() time.Time { return now }, TranscriptsDB: path}
	run := func() *WhatsAppBridgeSummary {
		sum, err := ImportWhatsAppBridge(t.Context(), st, &Runtime{Client: client}, bridge, opts)
		require.NoError(err)
		return sum
	}
	body := func(waID string) string {
		ids, err := st.MessageExistsBatch(source.ID, []string{waID})
		require.NoError(err)
		require.NotZero(ids[waID], waID)
		text, err := st.GetMessageBodyText(t.Context(), ids[waID])
		require.NoError(err)
		return text
	}

	db, err := sql.Open("sqlite3", path)
	require.NoError(err)
	defer func() { _ = db.Close() }()
	publish := func(waID, text string, rev int) {
		_, err := db.Exec(`INSERT INTO transcripts VALUES (?, ?, ?)
			ON CONFLICT(message_id) DO UPDATE SET text = excluded.text, rev = excluded.rev`, waID, text, rev)
		require.NoError(err)
	}

	// The file does not exist yet: messages are archived all the same.
	f.exec(t, `UPDATE message SET part_id = 'hidden', room_receiver = 'nobody' WHERE mxid = '$VOICE-1'`)
	assert.Equal(int64(2), run().MessagesAdded)
	assert.Equal("[audio]", body("VOICE-2"))

	// VOICE-1 arrives with its text; the two archived ones are rewritten.
	_, err = db.Exec(`CREATE TABLE transcripts (message_id TEXT PRIMARY KEY, text TEXT NOT NULL, rev INTEGER NOT NULL)`)
	require.NoError(err)
	publish("VOICE-1", " On se voit demain ", 1)
	publish("VOICE-2", "Rendez-vous au belvédère", 2)
	publish("VOICE-OLD", "message de l'an dernier", 3)
	publish("TEXT-1", "must not replace text", 4)
	publish("UNKNOWN", "no such message", 5)
	f.exec(t, `UPDATE message SET part_id = '', room_receiver = '33600000001' WHERE mxid = '$VOICE-1'`)
	sum := run()
	assert.Equal(int64(1), sum.MessagesAdded)
	assert.Equal(int64(2), sum.MessagesUpdated)
	assert.Equal("[audio] On se voit demain", body("VOICE-1"))
	assert.Equal("[audio] Rendez-vous au belvédère", body("VOICE-2"))
	assert.Equal("[audio] message de l'an dernier", body("VOICE-OLD"))
	assert.Equal("plain text", body("TEXT-1"))
	var snippet string
	require.NoError(st.DB().QueryRow(`SELECT snippet FROM messages WHERE source_message_id = 'VOICE-2'`).Scan(&snippet))
	assert.Equal("[audio] Rendez-vous au belvédère", snippet)
	if st.FTS5Available() && !st.IsPostgreSQL() {
		var hits int
		require.NoError(st.DB().QueryRow(`SELECT COUNT(*) FROM messages_fts WHERE messages_fts MATCH 'belvédère'`).Scan(&hits))
		assert.Equal(1, hits, "spoken words are searchable")
	}

	// Nothing new: no write. A corrected transcript replaces the old one.
	sum = run()
	assert.Zero(sum.MessagesAdded + sum.MessagesUpdated)
	publish("VOICE-1", "On se voit lundi", 6)
	assert.Equal(int64(1), run().MessagesUpdated)
	assert.Equal("[audio] On se voit lundi", body("VOICE-1"))
	opts.Full = true
	assert.Zero(run().MessagesUpdated, "a full run applies the same texts again without writes")
}
