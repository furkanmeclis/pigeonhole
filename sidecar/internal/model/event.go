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

	// Processing and Transcript are only set by the transcription extension. Both are nil
	// (and omitted from JSON) when it is off, so events keep their 0.0.1 shape.
	Processing *Processing `json:"processing,omitempty"`
	Transcript *Transcript `json:"transcript,omitempty"`

	// Alert is set by the keyword alerts extension on the copy delivered to monitors when the
	// message matches one of the owner's keywords; nil (omitted) otherwise.
	Alert *Alert `json:"alert,omitempty"`
	// History is set only on history_filled and history_fill_failed events (fetch_history).
	History *HistoryFill `json:"history,omitempty"`

	// Backfill marks a message the phone sent on request (fetch_history). It is stored but not
	// delivered to monitors, and a replay from a cursor leaves it out. Never sent to agents.
	Backfill bool `json:"-"`
}

// Alert lists the owner's keywords a message matched.
type Alert struct {
	Keywords []string `json:"keywords"`
}

// HistoryFill reports the outcome of an on-demand history request: Count messages of the chat
// were stored (history_filled), or Reason says why none arrived (history_fill_failed).
type HistoryFill struct {
	Count  int    `json:"count"`
	Reason string `json:"reason,omitempty"`
}

// Processing tells an agent that an extension is still working on the message.
type Processing struct {
	Status string `json:"status"` // "pending"
	Kind   string `json:"kind"`   // "transcript"
	Note   string `json:"note"`
}

// Segment is one timed piece of a video transcript (seconds from the start).
type Segment struct {
	Start float64 `json:"start"`
	End   float64 `json:"end"`
	Lang  string  `json:"lang"`
	Text  string  `json:"text"`
}

// Keyframe is a still image taken from a video at AtS seconds; Index is 1-based.
type Keyframe struct {
	Index int     `json:"index"`
	AtS   float64 `json:"at_s"`
}

// Transcript is the result of transcribing a voice, audio or video message.
//
// Status is done, failed or cancelled. Error (failed/cancelled only) is one of:
// tool_missing, model_missing, timeout, decode_error, too_long, download_failed,
// interrupted, cancelled, busy.
type Transcript struct {
	Status    string     `json:"status"`
	Text      string     `json:"text,omitempty"`
	Segments  []Segment  `json:"segments,omitempty"`
	Languages []string   `json:"languages,omitempty"`
	Model     string     `json:"model,omitempty"`
	DurationS float64    `json:"duration_s,omitempty"`
	Keyframes []Keyframe `json:"keyframes,omitempty"`
	Error     string     `json:"error,omitempty"`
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
