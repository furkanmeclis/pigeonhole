package wa

import (
	"encoding/json"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

var testTS = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

func mk(msg *waE2E.Message) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:   types.NewJID("905551112233", types.DefaultUserServer),
				Sender: types.NewJID("905551112233", types.DefaultUserServer),
			},
			ID:        "MSG1",
			PushName:  "Ali",
			Timestamp: testTS,
		},
		RawMessage: msg,
	}
}

func TestNormalize_Text(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{Conversation: proto.String("selam")}))
	if !ok || ev.Type != "text" || ev.Text != "selam" || ev.ID != "MSG1" {
		t.Fatalf("got %+v ok=%v", ev, ok)
	}
	if ev.Chat != "905551112233@s.whatsapp.net" || ev.Sender != ev.Chat || ev.SenderName != "Ali" || !ev.TS.Equal(testTS) || ev.FromMe {
		t.Fatalf("meta %+v", ev)
	}
	if ev.ChatName != "" {
		t.Fatal("ChatName must be empty")
	}
}

func TestNormalize_ExtendedTextWithQuote(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("cevap"),
		ContextInfo: &waE2E.ContextInfo{
			StanzaID:      proto.String("Q1"),
			Participant:   proto.String("905559998877:12@s.whatsapp.net"),
			QuotedMessage: &waE2E.Message{Conversation: proto.String("soru")},
		},
	}}))
	if !ok || ev.Type != "text" || ev.Text != "cevap" || ev.Quoted == nil {
		t.Fatalf("got %+v", ev)
	}
	q := ev.Quoted
	if q.ID != "Q1" || q.Text != "soru" || q.Sender != "905559998877@s.whatsapp.net" {
		t.Fatalf("quoted %+v", q)
	}
}

func TestNormalize_ImageCaption(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Caption: proto.String("foto"), Mimetype: proto.String("image/jpeg"), FileLength: proto.Uint64(1234),
	}}))
	if !ok || ev.Type != "image" || ev.Text != "foto" || ev.Media == nil {
		t.Fatalf("got %+v", ev)
	}
	m := ev.Media
	if m.Kind != "image" || m.Mime != "image/jpeg" || m.Size != 1234 || m.Caption != "foto" {
		t.Fatalf("media %+v", m)
	}
}

func TestNormalize_Reaction(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
		Key:  &waCommon.MessageKey{ID: proto.String("TARGET")},
		Text: proto.String("👍"),
	}}))
	if !ok || ev.Type != "reaction" || ev.ID != "MSG1" || ev.Reaction == nil || ev.Reaction.TargetID != "TARGET" || ev.Reaction.Emoji != "👍" {
		t.Fatalf("got %+v", ev)
	}
}

func TestNormalize_ReactionRemoved(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
		Key: &waCommon.MessageKey{ID: proto.String("TARGET")}, Text: proto.String(""),
	}}))
	if !ok || ev.Type != "reaction" || ev.Reaction == nil || ev.Reaction.Emoji != "" || ev.Reaction.TargetID != "TARGET" {
		t.Fatalf("got %+v ok=%v", ev, ok)
	}
}

func TestNormalize_Edit(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type:          waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(),
		Key:           &waCommon.MessageKey{ID: proto.String("TARGET")},
		EditedMessage: &waE2E.Message{Conversation: proto.String("yeni")},
	}}))
	if !ok || ev.Type != "edit" || ev.ID != "TARGET" || ev.Text != "yeni" || !ev.Edited {
		t.Fatalf("got %+v ok=%v", ev, ok)
	}
}

func TestNormalize_Revoke(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(),
		Key:  &waCommon.MessageKey{ID: proto.String("TARGET")},
	}}))
	if !ok || ev.Type != "revoke" || ev.ID != "TARGET" || !ev.Revoked || ev.Text != "" {
		t.Fatalf("got %+v ok=%v", ev, ok)
	}
}

func TestNormalize_FromMe(t *testing.T) {
	e := mk(&waE2E.Message{Conversation: proto.String("x")})
	e.Info.IsFromMe = true
	ev, ok := Normalize(e)
	if !ok || !ev.FromMe {
		t.Fatalf("got %+v", ev)
	}
}

func TestNormalize_ProtocolIgnored(t *testing.T) {
	for _, m := range []*waE2E.Message{
		{ProtocolMessage: &waE2E.ProtocolMessage{Type: waE2E.ProtocolMessage_HISTORY_SYNC_NOTIFICATION.Enum()}},
		{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{}},
		{PollUpdateMessage: &waE2E.PollUpdateMessage{}},
		{KeepInChatMessage: &waE2E.KeepInChatMessage{}},
		nil,
	} {
		if ev, ok := Normalize(mk(m)); ok {
			t.Fatalf("expected false, got %+v", ev)
		}
	}
}

func TestNormalize_ViewOnceUnwrapped(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{ViewOnceMessage: &waE2E.FutureProofMessage{
		Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("bir kez"), Mimetype: proto.String("image/jpeg")}},
	}}))
	if !ok || ev.Type != "image" || ev.Text != "bir kez" {
		t.Fatalf("got %+v ok=%v", ev, ok)
	}
}

func TestNormalize_VoiceNote(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{AudioMessage: &waE2E.AudioMessage{
		Mimetype: proto.String("audio/ogg; codecs=opus"), PTT: proto.Bool(true), FileLength: proto.Uint64(99),
	}}))
	if !ok || ev.Type != "audio" || ev.Media == nil || ev.Media.Kind != "voice" || ev.Media.Size != 99 {
		t.Fatalf("got %+v", ev)
	}
	ev, _ = Normalize(mk(&waE2E.Message{AudioMessage: &waE2E.AudioMessage{Mimetype: proto.String("audio/mpeg")}}))
	if ev.Media.Kind != "audio" {
		t.Fatalf("kind %q", ev.Media.Kind)
	}
}

func TestNormalize_DocumentWithCaption(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{DocumentWithCaptionMessage: &waE2E.FutureProofMessage{
		Message: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			Caption: proto.String("rapor"), Mimetype: proto.String("application/pdf"), FileLength: proto.Uint64(5000),
		}},
	}}))
	if !ok || ev.Type != "document" || ev.Text != "rapor" || ev.Media == nil || ev.Media.Kind != "document" || ev.Media.Mime != "application/pdf" {
		t.Fatalf("got %+v ok=%v", ev, ok)
	}
}

func TestNormalize_DeviceSuffixStripped(t *testing.T) {
	e := mk(&waE2E.Message{Conversation: proto.String("x")})
	e.Info.Sender = types.JID{User: "905551112233", Device: 7, Server: types.DefaultUserServer}
	e.Info.Chat = types.NewJID("123456", types.GroupServer)
	ev, _ := Normalize(e)
	if ev.Sender != "905551112233@s.whatsapp.net" || ev.Chat != "123456@g.us" {
		t.Fatalf("got %q %q", ev.Sender, ev.Chat)
	}
}

func TestNormalize_LocationContactOther(t *testing.T) {
	ev, ok := Normalize(mk(&waE2E.Message{LocationMessage: &waE2E.LocationMessage{
		DegreesLatitude: proto.Float64(41.5), DegreesLongitude: proto.Float64(29), Name: proto.String("Ofis"),
	}}))
	if !ok || ev.Type != "location" || ev.Text != "41.5,29 Ofis" {
		t.Fatalf("loc %+v", ev)
	}
	ev, ok = Normalize(mk(&waE2E.Message{ContactsArrayMessage: &waE2E.ContactsArrayMessage{Contacts: []*waE2E.ContactMessage{
		{DisplayName: proto.String("A")}, {DisplayName: proto.String("B")},
	}}}))
	if !ok || ev.Type != "contact" || ev.Text != "A, B" {
		t.Fatalf("contacts %+v", ev)
	}
	ev, ok = Normalize(mk(&waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("C")}}))
	if !ok || ev.Type != "contact" || ev.Text != "C" {
		t.Fatalf("contact %+v", ev)
	}
	ev, ok = Normalize(mk(&waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{}}))
	if !ok || ev.Type != "other" {
		t.Fatalf("other %+v ok=%v", ev, ok)
	}
}

func TestNormalize_JSONShape(t *testing.T) {
	e := mk(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Caption: proto.String("c"), Mimetype: proto.String("image/png"),
		ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("Q1")},
	}})
	ev, _ := Normalize(e)
	b, _ := json.Marshal(ev)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"id", "chat", "sender", "from_me", "timestamp", "type", "text", "media", "quoted"} {
		if _, ok := m[k]; !ok {
			t.Fatalf("missing %q in %s", k, b)
		}
	}
	if m["media"].(map[string]any)["kind"] != "image" || m["quoted"].(map[string]any)["id"] != "Q1" {
		t.Fatalf("nested %s", b)
	}
	r, _ := Normalize(mk(&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{Key: &waCommon.MessageKey{ID: proto.String("T")}, Text: proto.String("x")}}))
	b, _ = json.Marshal(r)
	json.Unmarshal(b, &m)
	if m["reaction"].(map[string]any)["target_id"] != "T" {
		t.Fatalf("reaction %s", b)
	}
}
