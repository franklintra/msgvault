package matrix

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"go.kenn.io/msgvault/internal/store"
	"go.kenn.io/msgvault/internal/textutil"
	"maunium.net/go/mautrix/event"
)

// An external transcriber can publish the text of WhatsApp voice notes in a
// small SQLite file:
//
//	CREATE TABLE transcripts (
//	  message_id TEXT PRIMARY KEY, -- WhatsApp message ID
//	  text       TEXT NOT NULL,
//	  rev        INTEGER NOT NULL  -- grows with every insert or change
//	)
//
// A voice note whose text is known when it is archived gets it in its body at
// once. One whose text comes later is rewritten by the next run, which finds
// it by rev. Speech then reads, searches and embeds like any other message.

// whatsAppAudioLabel starts the body of every archived WhatsApp audio message.
const whatsAppAudioLabel = "[audio]"

type whatsAppTranscript struct {
	MessageID string
	Text      string
	Rev       int64
}

type whatsAppTranscripts struct {
	byID  map[string]string
	byRev []whatsAppTranscript
}

// whatsAppBridgeState is the cursor a bridge sync run records on completion.
type whatsAppBridgeState struct {
	// TranscriptRev is the last voice note transcript already applied.
	TranscriptRev int64 `json:"transcript_rev,omitzero"`
}

func loadWhatsAppBridgeState(ctx context.Context, s *store.Store, sourceID int64) (whatsAppBridgeState, error) {
	var state whatsAppBridgeState
	previous, err := s.GetLastSuccessfulSyncByType(ctx, sourceID, WhatsAppBridgeSyncType)
	if errors.Is(err, store.ErrSyncRunNotFound) || (err == nil && previous.CursorAfter.String == "") {
		return state, nil
	}
	if err != nil {
		return state, err
	}
	if err := json.Unmarshal([]byte(previous.CursorAfter.String), &state); err != nil {
		slog.Warn("WhatsApp bridge state unreadable; applying every transcript again", "source_id", sourceID, "error", err)
		return whatsAppBridgeState{}, nil
	}
	return state, nil
}

// loadWhatsAppTranscripts reads the transcript file read-only.
func loadWhatsAppTranscripts(ctx context.Context, path string) (*whatsAppTranscripts, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve WhatsApp transcript database path: %w", err)
	}
	if _, err := os.Stat(abs); err != nil {
		return nil, fmt.Errorf("open WhatsApp transcript database: %w", err)
	}
	dsn := (&url.URL{Scheme: "file", Path: filepath.ToSlash(abs), RawQuery: "mode=ro&_busy_timeout=5000"}).String()
	db, err := sql.Open("sqlite3", dsn)
	if err != nil {
		return nil, fmt.Errorf("open WhatsApp transcript database: %w", err)
	}
	defer func() { _ = db.Close() }()
	rows, err := db.QueryContext(ctx, `SELECT message_id, text, rev FROM transcripts`)
	if err != nil {
		return nil, fmt.Errorf("read WhatsApp transcripts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	result := &whatsAppTranscripts{byID: map[string]string{}}
	for rows.Next() {
		var item whatsAppTranscript
		if err := rows.Scan(&item.MessageID, &item.Text, &item.Rev); err != nil {
			return nil, fmt.Errorf("read WhatsApp transcripts: %w", err)
		}
		item.Text = strings.TrimSpace(textutil.SanitizeTerminalMultiline(item.Text))
		if item.MessageID == "" || item.Text == "" {
			continue
		}
		result.byID[item.MessageID] = item.Text
		result.byRev = append(result.byRev, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read WhatsApp transcripts: %w", err)
	}
	slices.SortFunc(result.byRev, func(a, b whatsAppTranscript) int { return cmp.Compare(a.Rev, b.Rev) })
	return result, nil
}

// transcribedBody returns the body of a bridged message with its transcript,
// or body unchanged when the message is not audio or has none.
func (t *whatsAppTranscripts) transcribedBody(waID string, content *event.MessageEventContent, body string) string {
	if t == nil || content == nil || content.MsgType != event.MsgAudio {
		return body
	}
	if text := t.byID[waID]; text != "" {
		return whatsAppAudioLabel + " " + text
	}
	return body
}

// after returns the transcripts published since rev, oldest first.
func (t *whatsAppTranscripts) after(rev int64) []whatsAppTranscript {
	if t == nil {
		return nil
	}
	i, _ := slices.BinarySearchFunc(t.byRev, rev+1, func(item whatsAppTranscript, target int64) int {
		return cmp.Compare(item.Rev, target)
	})
	return t.byRev[i:]
}

// applyTranscripts writes the transcripts published since rev into messages
// that are already archived, and returns the last rev seen. A transcript whose
// message is not archived yet needs nothing: importMessage reads it then.
func (imp *whatsAppBridgeImporter) applyTranscripts(ctx context.Context, rev int64) (int64, error) {
	for batch := range slices.Chunk(imp.transcripts.after(rev), 500) {
		ids := make([]string, 0, len(batch))
		for _, item := range batch {
			ids = append(ids, item.MessageID)
		}
		archived, err := imp.store.StoredMessagesContext(ctx, imp.sourceID, whatsAppBridgeRawFormat, ids)
		if err != nil {
			return rev, err
		}
		for _, item := range batch {
			if err := ctx.Err(); err != nil {
				return rev, err
			}
			message, ok := archived[item.MessageID]
			if ok && !message.DeletedFromSourceAt.Valid {
				changed, err := imp.applyTranscript(ctx, message, item.Text)
				if err != nil {
					return rev, fmt.Errorf("transcript of message %s: %w", item.MessageID, err)
				}
				if changed {
					imp.sum.MessagesUpdated++
				}
			}
			rev = max(rev, item.Rev)
		}
	}
	return rev, nil
}

func (imp *whatsAppBridgeImporter) applyTranscript(ctx context.Context, message store.StoredMessage, text string) (bool, error) {
	current, err := imp.store.GetMessageBodyText(ctx, message.ID)
	if err != nil {
		return false, err
	}
	body := whatsAppAudioLabel + " " + text
	// Only an audio message may be rewritten, whatever the file says.
	if current == body || !strings.HasPrefix(current, whatsAppAudioLabel) {
		return false, nil
	}
	return true, imp.store.ReplaceChatMessageTextContext(ctx, message.ID, body, sql.NullString{String: snippet(body), Valid: true})
}
