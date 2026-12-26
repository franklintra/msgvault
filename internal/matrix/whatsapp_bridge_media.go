package matrix

import (
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"go.kenn.io/msgvault/internal/attachmentpolicy"
	"go.kenn.io/msgvault/internal/store"
	"maunium.net/go/mautrix/event"
)

// Bridged WhatsApp media keeps one attachment row per media message, keyed by
// its Matrix content URI like the Matrix importer's rows. The bridge
// re-uploads each file to the homeserver, so the bytes stay downloadable
// there after WhatsApp drops them. Which types are downloaded is a policy
// choice (documents by default); the other rows record the media without
// bytes so readers and later matchers can find it.

// whatsAppBridgeMediaDiscoveryVersion marks a bridge source whose archived
// messages were all scanned for media. Raising it rescans them once.
const whatsAppBridgeMediaDiscoveryVersion = 1

// whatsAppBridgeState is the cursor a bridge sync run records on completion.
type whatsAppBridgeState struct {
	MediaDiscoveryVersion int `json:"media_discovery_version,omitzero"`
	// TranscriptRev is the last voice note transcript already applied.
	TranscriptRev int64 `json:"transcript_rev,omitzero"`
}

// whatsAppMediaDetails gives a bridged media row its WhatsApp media type and
// the dimensions the bridge reported.
func whatsAppMediaDetails(ref *store.AttachmentRef, content *event.MessageEventContent, eventType event.Type) {
	ref.MediaType = whatsAppMediaType(content, eventType)
	if info := content.Info; info != nil {
		ref.Width, ref.Height, ref.DurationMS = int64(max(info.Width, 0)), int64(max(info.Height, 0)), int64(max(info.Duration, 0))
	}
}

// whatsAppMediaType maps bridged content to the attachments.media_type
// vocabulary the native WhatsApp importers use.
func whatsAppMediaType(content *event.MessageEventContent, eventType event.Type) string {
	if eventType == event.EventSticker {
		return "sticker"
	}
	gif := content.Info != nil && content.Info.MauGIF
	switch content.MsgType {
	case event.MsgImage:
		if gif {
			return "gif"
		}
		return "image"
	case event.MsgVideo:
		if gif {
			return "gif"
		}
		return "video"
	case event.MsgAudio:
		if content.MSC3245Voice != nil {
			return "voice_note"
		}
		return "audio"
	case event.MsgFile:
		return "document"
	}
	return strings.TrimPrefix(string(content.MsgType), "m.")
}

// bridgedMediaContent decodes a stored bridged message and returns its media:
// the event's own content, or the media of the edit that replaced it. The
// content is nil when the message carries no media.
func bridgedMediaContent(raw []byte) (event.Type, *event.MessageEventContent, error) {
	var stored whatsAppBridgeRaw
	if err := json.Unmarshal(raw, &stored); err != nil {
		return event.Type{}, nil, fmt.Errorf("decode bridged WhatsApp event: %w", err)
	}
	evt := stored.Event
	if evt == nil {
		return event.Type{}, nil, errors.New("bridged WhatsApp raw form has no event")
	}
	if (evt.Type != event.EventMessage && evt.Type != event.EventSticker) || !parseContent(evt) {
		return evt.Type, nil, nil
	}
	content := mediaContent(evt)
	if stored.Edit != nil && parseContent(stored.Edit) {
		if replacement := mediaContent(stored.Edit).NewContent; replacement != nil && replacement.MsgType.IsMedia() &&
			(replacement.URL != "" || replacement.File != nil) {
			content = replacement
		}
	}
	if !content.MsgType.IsMedia() {
		return evt.Type, nil, nil
	}
	return evt.Type, content, nil
}

// bridgeConversation is the media policy context of a bridged chat key.
func bridgeConversation(chatKey string) attachmentpolicy.Conversation {
	if strings.HasSuffix(chatKey, "@g.us") {
		return attachmentpolicy.Conversation{Type: "group_chat"}
	}
	return attachmentpolicy.Conversation{Type: "direct_chat"}
}

// recordMedia writes the attachment row of a just-persisted bridged message
// and downloads its bytes when the policy keeps that type.
func (imp *whatsAppBridgeImporter) recordMedia(ctx context.Context, messageID int64, eventType event.Type, content *event.MessageEventContent, chatKey string) error {
	if imp.media == nil || content == nil || !content.MsgType.IsMedia() {
		return nil
	}
	return imp.media.persistMedia(ctx, messageID, content, eventType, bridgeConversation(chatKey), imp.mediaOpts, imp.mediaSum)
}

// loadArchivedMedia reads the media of an archived bridged message.
func (imp *whatsAppBridgeImporter) loadArchivedMedia(ctx context.Context, messageID int64) (event.Type, *event.MessageEventContent, error) {
	raw, err := imp.store.GetMessageRawContext(ctx, messageID)
	if err != nil {
		return event.Type{}, nil, fmt.Errorf("%w %d: %w", errReadArchivedEvent, messageID, err)
	}
	eventType, content, err := bridgedMediaContent(raw)
	if err != nil {
		return eventType, nil, err
	}
	if content == nil {
		return eventType, &event.MessageEventContent{MsgType: event.MsgText}, nil
	}
	return eventType, content, nil
}

// backfillMedia gives already-archived bridged messages their media rows,
// once per discovery version or on a full run, then retries the downloads
// that are still due.
func (imp *whatsAppBridgeImporter) backfillMedia(ctx context.Context, discover bool) error {
	if imp.media == nil {
		return nil
	}
	if discover {
		var after int64
		for {
			items, err := imp.store.ListRawMessagesWithoutProviderAttachmentsContext(ctx, imp.sourceID, whatsAppBridgeRawFormat, "matrix:", after, 500)
			if err != nil {
				return fmt.Errorf("list bridged WhatsApp messages without media: %w", err)
			}
			if len(items) == 0 {
				break
			}
			for _, item := range items {
				after = item.MessageID
				if err := ctx.Err(); err != nil {
					return err
				}
				eventType, content, err := imp.loadArchivedMedia(ctx, item.MessageID)
				if err != nil {
					if errors.Is(err, errReadArchivedEvent) {
						return err
					}
					slog.Warn("skip unreadable bridged WhatsApp event", "message_id", item.MessageID, "error", err)
					continue
				}
				if !content.MsgType.IsMedia() {
					continue
				}
				conversation := bridgeConversation(item.ChatID)
				if err := imp.media.persistMedia(ctx, item.MessageID, content, eventType, conversation, imp.mediaOpts, imp.mediaSum); err != nil {
					return fmt.Errorf("record media of message %s: %w", item.SourceMessageID, err)
				}
			}
		}
	}
	return imp.media.retryArchivedMediaWith(ctx, imp.sourceID, imp.mediaOpts, imp.mediaSum, imp.loadArchivedMedia)
}
