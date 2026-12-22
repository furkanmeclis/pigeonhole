package wa

import "go.mau.fi/whatsmeow/proto/waE2E"

type mediaInfo struct {
	typ, kind, mime, caption string
	size                     int64
	ctx                      *waE2E.ContextInfo
}

// mediaOf extracts media details from m, or nil when m is not a media message.
// PTT audio gets Kind "voice" (Type stays "audio").
func mediaOf(m *waE2E.Message) *mediaInfo {
	switch {
	case m == nil:
		return nil
	case m.ImageMessage != nil:
		x := m.ImageMessage
		return &mediaInfo{"image", "image", x.GetMimetype(), x.GetCaption(), int64(x.GetFileLength()), x.GetContextInfo()}
	case m.VideoMessage != nil:
		x := m.VideoMessage
		return &mediaInfo{"video", "video", x.GetMimetype(), x.GetCaption(), int64(x.GetFileLength()), x.GetContextInfo()}
	case m.AudioMessage != nil:
		x := m.AudioMessage
		kind := "audio"
		if x.GetPTT() {
			kind = "voice"
		}
		return &mediaInfo{"audio", kind, x.GetMimetype(), "", int64(x.GetFileLength()), x.GetContextInfo()}
	case m.DocumentMessage != nil:
		x := m.DocumentMessage
		return &mediaInfo{"document", "document", x.GetMimetype(), x.GetCaption(), int64(x.GetFileLength()), x.GetContextInfo()}
	case m.StickerMessage != nil:
		x := m.StickerMessage
		return &mediaInfo{"sticker", "sticker", x.GetMimetype(), "", int64(x.GetFileLength()), x.GetContextInfo()}
	}
	return nil
}
