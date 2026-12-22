package wa

import (
	"bytes"
	"testing"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestNormalize_MediaRawRoundTrips(t *testing.T) {
	img := &waE2E.ImageMessage{
		Mimetype: proto.String("image/jpeg"), DirectPath: proto.String("/v/t62/x"),
		MediaKey: []byte{1, 2, 3}, FileSHA256: []byte{4}, FileEncSHA256: []byte{5}, FileLength: proto.Uint64(10),
	}
	ev, ok := Normalize(mk(&waE2E.Message{ImageMessage: img}))
	if !ok || ev.Media == nil || len(ev.Media.Raw) == 0 {
		t.Fatalf("raw missing: %+v", ev.Media)
	}
	var back waE2E.ImageMessage
	if err := proto.Unmarshal(ev.Media.Raw, &back); err != nil {
		t.Fatal(err)
	}
	if back.GetDirectPath() != "/v/t62/x" || !bytes.Equal(back.GetMediaKey(), []byte{1, 2, 3}) {
		t.Fatalf("round trip: %v", &back)
	}
	for _, m := range []*waE2E.Message{
		{VideoMessage: &waE2E.VideoMessage{DirectPath: proto.String("v")}},
		{AudioMessage: &waE2E.AudioMessage{DirectPath: proto.String("a"), PTT: proto.Bool(true)}},
		{DocumentMessage: &waE2E.DocumentMessage{DirectPath: proto.String("d")}},
		{StickerMessage: &waE2E.StickerMessage{DirectPath: proto.String("s")}},
	} {
		ev, ok := Normalize(mk(m))
		if !ok || ev.Media == nil || len(ev.Media.Raw) == 0 {
			t.Fatalf("raw missing for %v", m)
		}
		sub, err := UnmarshalMedia(ev.Media.Kind, ev.Media.Raw)
		if err != nil || sub.GetDirectPath() == "" {
			t.Fatalf("UnmarshalMedia(%s): %v %v", ev.Media.Kind, sub, err)
		}
	}
}

// Live edits arrive as EditedMessage{ProtocolMessage{MESSAGE_EDIT}}; UnwrapRaw exposes the
// ProtocolMessage, so the target ID is used.
func TestNormalize_EditWrapper(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
			Key:           &waCommon.MessageKey{ID: proto.String("TARGET")},
			EditedMessage: &waE2E.Message{Conversation: proto.String("yeni")},
		},
	}}}))
	if !ok || ev.Type != "edit" || ev.ID != "TARGET" || ev.Text != "yeni" {
		t.Fatalf("got %+v ok=%v", ev, ok)
	}
}

// Fallback kept: an EditedMessage without a ProtocolMessage is an edit keyed on Info.ID
// (whatsmeow's ParseWebMessage already sets Info.ID to the target for history edits).
func TestNormalize_EditWrapperWithoutProtocol(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{EditedMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
		Conversation: proto.String("yeni"),
	}}}))
	if !ok || ev.Type != "edit" || ev.ID != "MSG1" || ev.Text != "yeni" || !ev.Edited {
		t.Fatalf("got %+v ok=%v", ev, ok)
	}
}
