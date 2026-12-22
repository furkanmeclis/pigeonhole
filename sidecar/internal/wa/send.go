package wa

import (
	"context"
	"fmt"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

// Sender sends on the user's WhatsApp account.
//
// SECURITY: Sender performs NO authorization. It does not consult the permission gate, rate
// limits or the kill switch, and it will send to any chat it is given. Callers (the MCP layer)
// MUST check gate.CanSend and the limiter before every call, and must only pass replyTo /
// target events that were read from an allowed chat.
//
// Successful sends are fed through the ingest Pipeline (so monitors see them); the pipeline
// still drops them if the chat is not allowed.
type Sender interface {
	SendText(ctx context.Context, chat types.JID, text string, replyTo *model.Event) (string, error)
	SendReaction(ctx context.Context, target model.Event, emoji string) error
	SendMedia(ctx context.Context, chat types.JID, data []byte, kind, mime, caption string, replyTo *model.Event) (string, error)
	MarkRead(ctx context.Context, ev model.Event) error
	Typing(ctx context.Context, chat types.JID, on bool) error
}

var _ Sender = (*Client)(nil)

func replyContext(replyTo *model.Event) *waE2E.ContextInfo {
	if replyTo == nil || replyTo.ID == "" {
		return nil
	}
	ci := &waE2E.ContextInfo{
		StanzaID:      proto.String(replyTo.ID),
		QuotedMessage: &waE2E.Message{Conversation: proto.String(replyTo.Text)},
	}
	if replyTo.Sender != "" {
		ci.Participant = proto.String(replyTo.Sender)
	}
	return ci
}

func quotedFrom(replyTo *model.Event) *model.Quoted {
	if replyTo == nil || replyTo.ID == "" {
		return nil
	}
	return &model.Quoted{ID: replyTo.ID, Text: replyTo.Text, Sender: replyTo.Sender}
}

// outgoing builds the model.Event for an own send and feeds it to the pipeline.
func (c *Client) recordSent(ctx context.Context, cli *whatsmeow.Client, chat types.JID, resp whatsmeow.SendResponse, ev model.Event) {
	p := c.pipeline()
	if p == nil {
		return
	}
	chat = chat.ToNonAD()
	ev.ID = resp.ID
	ev.Chat = chat.String()
	ev.Sender = cli.Store.GetJID().ToNonAD().String()
	ev.FromMe = true
	ev.TS = resp.Timestamp
	if ev.TS.IsZero() {
		ev.TS = time.Now()
	}
	// The message is already sent: record it even if the caller's request is cancelled.
	p.Ingest(context.WithoutCancel(ctx), ev, chat)
}

// SendText sends a text message, optionally as a reply. See Sender for the security contract.
func (c *Client) SendText(ctx context.Context, chat types.JID, text string, replyTo *model.Event) (string, error) {
	cli := c.current()
	if cli == nil {
		return "", ErrNotConnected
	}
	msg := &waE2E.Message{Conversation: proto.String(text)}
	if ci := replyContext(replyTo); ci != nil {
		msg = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text), ContextInfo: ci}}
	}
	resp, err := cli.SendMessage(ctx, chat, msg)
	if err != nil {
		return "", err
	}
	c.recordSent(ctx, cli, chat, resp, model.Event{Type: "text", Text: text, Quoted: quotedFrom(replyTo)})
	return resp.ID, nil
}

// SendReaction reacts to target (empty emoji removes the reaction).
func (c *Client) SendReaction(ctx context.Context, target model.Event, emoji string) error {
	cli := c.current()
	if cli == nil {
		return ErrNotConnected
	}
	chat, err := types.ParseJID(target.Chat)
	if err != nil {
		return fmt.Errorf("wa: bad chat: %w", err)
	}
	sender, err := types.ParseJID(target.Sender)
	if err != nil {
		return fmt.Errorf("wa: bad sender: %w", err)
	}
	resp, err := cli.SendMessage(ctx, chat, cli.BuildReaction(chat, sender, target.ID, emoji))
	if err != nil {
		return err
	}
	c.recordSent(ctx, cli, chat, resp, model.Event{Type: "reaction", Reaction: &model.Reaction{TargetID: target.ID, Emoji: emoji}})
	return nil
}

// SendMedia uploads data and sends it as kind (image, video, audio, voice, document, sticker).
func (c *Client) SendMedia(ctx context.Context, chat types.JID, data []byte, kind, mimeType, caption string, replyTo *model.Event) (string, error) {
	cli := c.current()
	if cli == nil {
		return "", ErrNotConnected
	}
	var mt whatsmeow.MediaType
	switch kind {
	case "image", "sticker":
		mt = whatsmeow.MediaImage
	case "video":
		mt = whatsmeow.MediaVideo
	case "audio", "voice":
		mt = whatsmeow.MediaAudio
	case "document":
		mt = whatsmeow.MediaDocument
	default:
		return "", fmt.Errorf("wa: unsupported media kind %q", kind)
	}
	up, err := cli.Upload(ctx, data, mt)
	if err != nil {
		return "", fmt.Errorf("wa upload: %w", err)
	}
	ci := replyContext(replyTo)
	var capPtr *string
	if caption != "" {
		capPtr = proto.String(caption)
	}
	var (
		msg  *waE2E.Message
		sub  proto.Message
		typ  = kind
		size = uint64(len(data))
	)
	switch kind {
	case "image":
		x := &waE2E.ImageMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &size,
			Mimetype: proto.String(mimeType), Caption: capPtr, ContextInfo: ci}
		msg, sub = &waE2E.Message{ImageMessage: x}, x
	case "sticker":
		x := &waE2E.StickerMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &size,
			Mimetype: proto.String(mimeType), ContextInfo: ci}
		msg, sub, caption = &waE2E.Message{StickerMessage: x}, x, ""
	case "video":
		x := &waE2E.VideoMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &size,
			Mimetype: proto.String(mimeType), Caption: capPtr, ContextInfo: ci}
		msg, sub = &waE2E.Message{VideoMessage: x}, x
	case "audio", "voice":
		x := &waE2E.AudioMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &size,
			Mimetype: proto.String(mimeType), PTT: proto.Bool(kind == "voice"), ContextInfo: ci}
		msg, sub, typ, caption = &waE2E.Message{AudioMessage: x}, x, "audio", ""
	case "document":
		x := &waE2E.DocumentMessage{URL: &up.URL, DirectPath: &up.DirectPath, MediaKey: up.MediaKey,
			FileEncSHA256: up.FileEncSHA256, FileSHA256: up.FileSHA256, FileLength: &size,
			Mimetype: proto.String(mimeType), Caption: capPtr, ContextInfo: ci,
			FileName: proto.String("document" + extFor(mimeType, kind))}
		msg, sub = &waE2E.Message{DocumentMessage: x}, x
	}
	resp, err := cli.SendMessage(ctx, chat, msg)
	if err != nil {
		return "", err
	}
	c.recordSent(ctx, cli, chat, resp, model.Event{Type: typ, Text: caption, Quoted: quotedFrom(replyTo),
		Media: &model.Media{Kind: kind, Mime: mimeType, Size: int64(len(data)), Caption: caption, Raw: marshalRaw(sub)}})
	return resp.ID, nil
}

// MarkRead sends a read receipt for ev.
func (c *Client) MarkRead(ctx context.Context, ev model.Event) error {
	cli := c.current()
	if cli == nil {
		return ErrNotConnected
	}
	chat, err := types.ParseJID(ev.Chat)
	if err != nil {
		return fmt.Errorf("wa: bad chat: %w", err)
	}
	var sender types.JID
	if chat.Server == types.GroupServer {
		if sender, err = types.ParseJID(ev.Sender); err != nil {
			return fmt.Errorf("wa: bad sender: %w", err)
		}
	}
	return cli.MarkRead(ctx, []types.MessageID{ev.ID}, time.Now(), chat, sender)
}

// Typing toggles the composing indicator in chat.
func (c *Client) Typing(ctx context.Context, chat types.JID, on bool) error {
	cli := c.current()
	if cli == nil {
		return ErrNotConnected
	}
	st := types.ChatPresencePaused
	if on {
		st = types.ChatPresenceComposing
	}
	return cli.SendChatPresence(ctx, chat, st, types.ChatPresenceMediaText)
}
