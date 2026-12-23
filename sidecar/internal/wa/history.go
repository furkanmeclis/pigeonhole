package wa

import (
	"context"
	"time"

	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/histfill"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
)

// OnHistoryFilled sets the function told, after an ON_DEMAND history sync (the phone's answer
// to RequestHistory) went through the pipeline, how many messages were stored per canonical
// chat. Set it before Start.
func (c *Client) OnHistoryFilled(fn func(ctx context.Context, counts map[string]int)) {
	c.mu.Lock()
	c.onFilled = fn
	c.mu.Unlock()
}

func (c *Client) historyFilled(ctx context.Context, hs *waHistorySync.HistorySync, counts map[string]int) {
	if hs.GetSyncType() != waHistorySync.HistorySync_ON_DEMAND {
		return
	}
	c.mu.Lock()
	fn := c.onFilled
	c.mu.Unlock()
	if fn != nil {
		fn(ctx, counts)
	}
}

// RequestHistory asks the primary phone for up to count messages of chat older than anchor
// (the oldest stored message). The caller has checked that chat is allowed; the answer comes
// back as an ON_DEMAND history sync and takes the normal gate and store path.
//
// Without an anchor the request names only the chat and the current time; WhatsApp expects a
// known message, so the phone may answer with nothing.
func (c *Client) RequestHistory(ctx context.Context, chat types.JID, anchor *model.Event, count int) error {
	cli := c.current()
	if cli == nil || !cli.IsConnected() || !cli.IsLoggedIn() {
		return histfill.ErrNotConnected
	}
	info := &types.MessageInfo{MessageSource: types.MessageSource{Chat: chat.ToNonAD()}, Timestamp: time.Now()}
	if anchor != nil {
		info.ID, info.IsFromMe, info.Timestamp = anchor.ID, anchor.FromMe, anchor.TS
	}
	ctx, cancel := context.WithTimeout(ctx, waTimeout)
	defer cancel()
	_, err := cli.SendPeerMessage(ctx, cli.BuildHistorySyncRequest(info, count))
	return err
}
