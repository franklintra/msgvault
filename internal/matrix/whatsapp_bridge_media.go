package matrix

import (
	"strings"

	"go.kenn.io/msgvault/internal/store"
	"maunium.net/go/mautrix/event"
)

// The bridge re-uploads each WhatsApp file to the homeserver, so the bytes
// stay downloadable there after WhatsApp drops them. Which types are
// downloaded is a policy choice (documents by default); the other rows record
// the media without bytes so readers and later matchers can find it.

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
