// Package model holds the normalized WhatsApp event types shared across packages.
package model

import "time"

// Event is one normalized message-level event.
//
// Type is one of: text, image, video, audio, document, sticker, reaction, edit, revoke, ...
// For Type "edit" and "revoke", ID is the ID of the target message in Chat.
type Event struct {
	ID         string    `json:"id"`
	Chat       string    `json:"chat"`
	ChatName   string    `json:"chat_name,omitempty"`
	Sender     string    `json:"sender"`
	SenderName string    `json:"sender_name,omitempty"`
	FromMe     bool      `json:"from_me"`
	TS         time.Time `json:"timestamp"`
	Type       string    `json:"type"`
	Text       string    `json:"text,omitempty"`
	Media      *Media    `json:"media,omitempty"`
	Quoted     *Quoted   `json:"quoted,omitempty"`
	Reaction   *Reaction `json:"reaction,omitempty"`
	Edited     bool      `json:"edited,omitempty"`
	Revoked    bool      `json:"revoked,omitempty"`
}

// Media describes an attachment. Path is a local absolute path and never serialized.
// Raw is the serialized whatsmeow media sub-message (e.g. a *waE2E.ImageMessage) holding the
// keys needed to download the file later; it is never serialized either.
type Media struct {
	Kind    string `json:"kind"`
	Mime    string `json:"mime,omitempty"`
	Size    int64  `json:"size,omitempty"`
	Caption string `json:"caption,omitempty"`
	Path    string `json:"-"`
	Raw     []byte `json:"-"`
}

// Quoted is the message being replied to.
type Quoted struct {
	ID     string `json:"id"`
	Text   string `json:"text,omitempty"`
	Sender string `json:"sender,omitempty"`
}

// Reaction is an emoji reaction to TargetID (empty Emoji = removed).
type Reaction struct {
	TargetID string `json:"target_id"`
	Emoji    string `json:"emoji"`
}
