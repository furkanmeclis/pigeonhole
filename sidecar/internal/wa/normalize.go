// Package wa adapts whatsmeow to Pigeonhole's normalized event model.
package wa

import (
	"strconv"
	"strings"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

// Normalize converts a whatsmeow message event into a model.Event.
// It returns false for protocol/unsupported messages that carry no user content.
//
// For "edit" and "revoke" events Event.ID is the target message ID; for
// reactions it is the reaction message's own ID. LIDs are not resolved here.
func Normalize(evt *events.Message) (model.Event, bool) {
	if evt == nil {
		return model.Event{}, false
	}
	evt.UnwrapRaw()
	m := evt.Message
	if m == nil {
		return model.Event{}, false
	}
	ev := model.Event{
		ID:         evt.Info.ID,
		Chat:       evt.Info.Chat.ToNonAD().String(),
		Sender:     evt.Info.Sender.ToNonAD().String(),
		SenderName: evt.Info.PushName,
		FromMe:     evt.Info.IsFromMe,
		TS:         evt.Info.Timestamp,
	}

	switch {
	case m.ProtocolMessage != nil:
		return normalizeProtocol(ev, m.ProtocolMessage)
	case m.PollUpdateMessage != nil, m.KeepInChatMessage != nil:
		return model.Event{}, false
	case m.ReactionMessage != nil:
		ev.Type = "reaction"
		ev.Reaction = &model.Reaction{
			TargetID: m.ReactionMessage.GetKey().GetID(),
			Emoji:    m.ReactionMessage.GetText(),
		}
		return ev, true
	}

	if evt.IsEdit {
		// EditedMessage without a ProtocolMessage: keyed on Info.ID. Live edits carry a
		// ProtocolMessage (handled above); whatsmeow's ParseWebMessage strips it for history
		// edits but sets Info.ID to the target, so this branch is still correct there.
		ev.Type, ev.Edited, ev.Text = "edit", true, textOf(m)
		return ev, true
	}

	if mi := mediaOf(m); mi != nil {
		ev.Type = mi.typ
		ev.Media = &model.Media{Kind: mi.kind, Mime: mi.mime, Size: mi.size, Caption: mi.caption, Raw: marshalRaw(mi.msg)}
		ev.Text = mi.caption
		ev.Quoted = quotedOf(mi.ctx)
		return ev, true
	}

	if loc := m.LocationMessage; loc != nil {
		ev.Type = "location"
		ev.Text = strconv.FormatFloat(loc.GetDegreesLatitude(), 'f', -1, 64) + "," +
			strconv.FormatFloat(loc.GetDegreesLongitude(), 'f', -1, 64)
		if n := loc.GetName(); n != "" {
			ev.Text += " " + n
		}
		ev.Quoted = quotedOf(loc.GetContextInfo())
		return ev, true
	}
	if c := m.ContactMessage; c != nil {
		ev.Type, ev.Text = "contact", c.GetDisplayName()
		ev.Quoted = quotedOf(c.GetContextInfo())
		return ev, true
	}
	if ca := m.ContactsArrayMessage; ca != nil {
		var names []string
		for _, c := range ca.GetContacts() {
			if n := c.GetDisplayName(); n != "" {
				names = append(names, n)
			}
		}
		ev.Type, ev.Text = "contact", strings.Join(names, ", ")
		ev.Quoted = quotedOf(ca.GetContextInfo())
		return ev, true
	}

	if t := textOf(m); t != "" || m.ExtendedTextMessage != nil || m.Conversation != nil {
		ev.Type, ev.Text = "text", t
		if x := m.ExtendedTextMessage; x != nil {
			ev.Quoted = quotedOf(x.GetContextInfo())
		}
		return ev, true
	}

	if !hasContent(m) {
		return model.Event{}, false
	}
	ev.Type = "other"
	return ev, true
}

func normalizeProtocol(ev model.Event, p *waE2E.ProtocolMessage) (model.Event, bool) {
	target := p.GetKey().GetID()
	switch p.GetType() {
	case waE2E.ProtocolMessage_REVOKE:
		if target == "" {
			return model.Event{}, false
		}
		ev.ID, ev.Type, ev.Revoked = target, "revoke", true
		return ev, true
	case waE2E.ProtocolMessage_MESSAGE_EDIT:
		if target == "" {
			return model.Event{}, false
		}
		ev.ID, ev.Type, ev.Edited = target, "edit", true
		ev.Text = textOf(p.GetEditedMessage())
		return ev, true
	}
	return model.Event{}, false
}

// hasContent reports whether m carries any user-visible payload beyond protocol plumbing.
func hasContent(m *waE2E.Message) bool {
	return mediaOf(m) != nil ||
		m.LocationMessage != nil || m.ContactMessage != nil || m.ContactsArrayMessage != nil ||
		m.PollCreationMessage != nil || m.GetPollCreationMessageV2() != nil || m.GetPollCreationMessageV3() != nil ||
		m.LiveLocationMessage != nil || m.ButtonsMessage != nil || m.ListMessage != nil ||
		m.TemplateMessage != nil || m.GroupInviteMessage != nil || m.ProductMessage != nil
}

// textOf returns the best-effort plain text / caption of m.
func textOf(m *waE2E.Message) string {
	if m == nil {
		return ""
	}
	if t := m.GetConversation(); t != "" {
		return t
	}
	if t := m.GetExtendedTextMessage().GetText(); t != "" {
		return t
	}
	if mi := mediaOf(m); mi != nil {
		return mi.caption
	}
	return ""
}

func quotedOf(ci *waE2E.ContextInfo) *model.Quoted {
	if ci.GetStanzaID() == "" {
		return nil
	}
	q := &model.Quoted{ID: ci.GetStanzaID(), Text: textOf(ci.GetQuotedMessage())}
	if p := ci.GetParticipant(); p != "" {
		if jid, err := types.ParseJID(p); err == nil {
			q.Sender = jid.ToNonAD().String()
		} else {
			q.Sender = p
		}
	}
	return q
}
