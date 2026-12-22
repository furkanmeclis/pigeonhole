package wa

import (
	"fmt"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

type mediaInfo struct {
	typ, kind, mime, caption string
	size                     int64
	ctx                      *waE2E.ContextInfo
	msg                      proto.Message // the media sub-message (download keys)
}

// mediaOf extracts media details from m, or nil when m is not a media message.
// PTT audio gets Kind "voice" (Type stays "audio").
func mediaOf(m *waE2E.Message) *mediaInfo {
	switch {
	case m == nil:
		return nil
	case m.ImageMessage != nil:
		x := m.ImageMessage
		return &mediaInfo{"image", "image", x.GetMimetype(), x.GetCaption(), int64(x.GetFileLength()), x.GetContextInfo(), x}
	case m.VideoMessage != nil:
		x := m.VideoMessage
		return &mediaInfo{"video", "video", x.GetMimetype(), x.GetCaption(), int64(x.GetFileLength()), x.GetContextInfo(), x}
	case m.AudioMessage != nil:
		x := m.AudioMessage
		kind := "audio"
		if x.GetPTT() {
			kind = "voice"
		}
		return &mediaInfo{"audio", kind, x.GetMimetype(), "", int64(x.GetFileLength()), x.GetContextInfo(), x}
	case m.DocumentMessage != nil:
		x := m.DocumentMessage
		return &mediaInfo{"document", "document", x.GetMimetype(), x.GetCaption(), int64(x.GetFileLength()), x.GetContextInfo(), x}
	case m.StickerMessage != nil:
		x := m.StickerMessage
		return &mediaInfo{"sticker", "sticker", x.GetMimetype(), "", int64(x.GetFileLength()), x.GetContextInfo(), x}
	}
	return nil
}

// marshalRaw serializes the media sub-message; nil on failure (download then impossible).
func marshalRaw(m proto.Message) []byte {
	if m == nil {
		return nil
	}
	b, err := proto.Marshal(m)
	if err != nil || len(b) == 0 {
		return nil
	}
	return b
}

// UnmarshalMedia decodes Media.Raw back into the whatsmeow media sub-message for kind
// (image, video, audio, voice, document, sticker).
func UnmarshalMedia(kind string, raw []byte) (whatsmeow.DownloadableMessage, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("wa: no media keys stored")
	}
	var m interface {
		proto.Message
		whatsmeow.DownloadableMessage
	}
	switch kind {
	case "image":
		m = &waE2E.ImageMessage{}
	case "video":
		m = &waE2E.VideoMessage{}
	case "audio", "voice":
		m = &waE2E.AudioMessage{}
	case "document":
		m = &waE2E.DocumentMessage{}
	case "sticker":
		m = &waE2E.StickerMessage{}
	default:
		return nil, fmt.Errorf("wa: unsupported media kind %q", kind)
	}
	if err := proto.Unmarshal(raw, m); err != nil {
		return nil, fmt.Errorf("wa: decode media keys: %w", err)
	}
	return m, nil
}
