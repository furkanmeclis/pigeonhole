package wa

import (
	"context"
	"errors"
	"fmt"
	"go.mau.fi/whatsmeow/proto/waCompanionReg"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/rs/zerolog"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/whatsmeow"
	wastore "go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	_ "modernc.org/sqlite"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/gate"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// State is the WhatsApp connection state.
type State int32

// Connection states.
const (
	Disconnected State = iota
	Connecting
	WaitingQR
	Connected
	LoggedOut
)

func (s State) String() string {
	switch s {
	case Disconnected:
		return "disconnected"
	case Connecting:
		return "connecting"
	case WaitingQR:
		return "waiting_qr"
	case Connected:
		return "connected"
	case LoggedOut:
		return "logged_out"
	}
	return "unknown"
}

// Errors.
var (
	ErrNotOnWhatsApp = errors.New("wa: number is not on WhatsApp")
	ErrNotConnected  = errors.New("wa: client not started")
	ErrNoMedia       = errors.New("wa: message has no downloadable media")
	ErrBadNumber     = errors.New("wa: invalid phone number")
)

// GroupInfo is a joined group, for the UI's chat picker.
type GroupInfo struct {
	JID          string `json:"jid"`
	Name         string `json:"name"`
	Participants int    `json:"participants"`
}

const (
	nameTTL         = 10 * time.Minute
	releaseInterval = 30 * time.Second
	waTimeout       = 15 * time.Second
)

type cachedName struct {
	name string
	at   time.Time
}

// Client wraps a whatsmeow client: connection lifecycle, QR pairing, the event handler that
// feeds the Pipeline, and the Sender implementation (send.go).
type Client struct {
	log       zerolog.Logger
	db        *store.DB
	container *sqlstore.Container

	mu   sync.Mutex
	cli  *whatsmeow.Client
	pipe *Pipeline
	base context.Context // lifetime context from Start

	onFilled func(ctx context.Context, counts map[string]int) // ON_DEMAND history (history.go)

	state   atomic.Int32
	qr      chan string
	cbMu    sync.Mutex
	onState []func(State)
	looping atomic.Bool

	net      *netWatch
	watching atomic.Bool

	nmu   sync.Mutex
	names map[types.JID]cachedName
}

// Open opens (creating if needed) the whatsmeow device store at dbPath (wa.db, 0600) and
// prepares a client. It does not connect: call SetPipeline then Start.
func Open(ctx context.Context, dbPath string, db *store.DB, log zerolog.Logger) (*Client, error) {
	f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	f.Close()
	// Shown on the phone under Settings > Linked devices as "Pigeonhole" with a desktop icon.
	wastore.SetOSInfo("Pigeonhole", [3]uint32{0, 0, 1})
	wastore.DeviceProps.PlatformType = waCompanionReg.DeviceProps_DESKTOP.Enum()

	dsn := store.FileURI(dbPath) + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=synchronous(NORMAL)"
	container, err := sqlstore.New(ctx, "sqlite", dsn, redactLogger(waLog.Zerolog(log.With().Str("mod", "wa-store").Logger())))
	if errors.Is(err, dbutil.ErrUnsupportedDatabaseVersion) {
		return nil, db.NewerData(ctx, "wa.db: "+err.Error())
	}
	if err != nil {
		return nil, fmt.Errorf("wa store: %w", err)
	}
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if _, err := os.Stat(p); err == nil {
			_ = os.Chmod(p, 0o600)
		}
	}
	dev, err := container.GetFirstDevice(ctx)
	if err != nil {
		container.Close()
		return nil, fmt.Errorf("wa device: %w", err)
	}
	c := &Client{
		log:       log,
		db:        db,
		container: container,
		qr:        make(chan string, 1),
		names:     map[types.JID]cachedName{},
		base:      context.Background(),
		net:       newNetWatch(log),
	}
	c.cli = c.newWAClient(dev)
	return c, nil
}

func (c *Client) newWAClient(dev *wastore.Device) *whatsmeow.Client {
	cli := whatsmeow.NewClient(dev, redactLogger(waLog.Zerolog(c.log.With().Str("mod", "whatsmeow").Logger())))
	cli.AddEventHandler(c.handle)
	cli.SetWebsocketHTTPClient(c.net.httpClient())
	// Called after each failed reconnect. It does the waiting itself, so that a network change can
	// end the wait; whatsmeow's own wait grows without limit and is kept at zero.
	cli.AutoReconnectHook = func(error) bool {
		cli.AutoReconnectErrors = 0
		return c.net.backoff(c.ctx()) && c.current() == cli && c.State() != LoggedOut
	}
	return cli
}

// Close disconnects and closes the device store.
func (c *Client) Close() error {
	if cli := c.current(); cli != nil {
		cli.Disconnect()
	}
	return c.container.Close()
}

// SetPipeline sets the ingest pipeline. A nil p.Namer is set to the client's chat-name
// resolver and a nil p.LIDMap to app.db. Must be called before Start; with no pipeline
// every event is dropped.
func (c *Client) SetPipeline(p *Pipeline) {
	if p != nil && p.Namer == nil {
		p.Namer = c.chatName
	}
	if p != nil && p.LIDMap == nil && c.db != nil {
		p.LIDMap = c.db
	}
	c.mu.Lock()
	c.pipe = p
	c.mu.Unlock()
}

func (c *Client) current() *whatsmeow.Client {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cli
}

func (c *Client) pipeline() *Pipeline {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.pipe
}

func (c *Client) ctx() context.Context {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.base
}

// State returns the current connection state.
func (c *Client) State() State { return State(c.state.Load()) }

// OnState registers a callback invoked on every state change. Callbacks run synchronously, in
// registration order, on whatsmeow's event-handler goroutine (or the caller of Start/Logout):
// they MUST NOT block; dispatch slow work asynchronously.
func (c *Client) OnState(fn func(State)) {
	c.cbMu.Lock()
	c.onState = append(c.onState, fn)
	c.cbMu.Unlock()
}

func (c *Client) setState(s State) {
	if State(c.state.Swap(int32(s))) == s {
		return
	}
	c.log.Info().Str("state", s.String()).Msg("whatsapp state")
	c.cbMu.Lock()
	cbs := append(([]func(State))(nil), c.onState...)
	c.cbMu.Unlock()
	for _, fn := range cbs {
		fn(s)
	}
}

// QR returns the channel of pairing QR codes (capacity 1; a newer code replaces an unread one).
func (c *Client) QR() <-chan string { return c.qr }

func (c *Client) pushQR(code string) {
	for {
		select {
		case c.qr <- code:
			return
		default:
		}
		select {
		case <-c.qr: // drop the stale code
		default:
		}
	}
}

// Start connects. ctx is the client's lifetime context (QR channel, background release loop
// and event handling use it). With no paired device it starts QR pairing first (state
// WaitingQR, codes on QR()). After a logout a fresh device is created. With a paired device a
// network error is not returned: the client keeps trying in the background.
func (c *Client) Start(ctx context.Context) error {
	c.mu.Lock()
	c.base = ctx
	cli := c.cli
	var old *whatsmeow.Client
	if cli == nil || cli.Store.Deleted || c.State() == LoggedOut {
		old = cli
		cli = c.newWAClient(c.container.NewDevice())
		c.cli = cli
	}
	c.mu.Unlock()
	if old != nil { // network/DB work outside c.mu
		old.Disconnect()
		if old.Store.ID != nil && !old.Store.Deleted {
			_ = old.Store.Delete(ctx)
		}
	}

	if cli.IsConnected() {
		return nil
	}
	if cli.Store.ID == nil {
		qrCh, err := cli.GetQRChannel(ctx)
		if err != nil {
			return fmt.Errorf("wa qr: %w", err)
		}
		go c.watchQR(qrCh)
	}
	if c.watching.CompareAndSwap(false, true) {
		go func() {
			defer c.watching.Store(false)
			c.net.run(ctx)
		}()
	}
	// Started without a network (say, at login): keep trying, unless a reconnect loop already does.
	// Pairing is not retried, so there the error goes to the caller.
	cli.InitialAutoReconnect = cli.Store.ID != nil && !c.net.retrying()
	c.setState(Connecting)
	if err := cli.Connect(); err != nil {
		c.setState(Disconnected)
		return fmt.Errorf("wa connect: %w", err)
	}
	if c.looping.CompareAndSwap(false, true) {
		go c.releaseLoop(ctx)
	}
	return nil
}

func (c *Client) watchQR(ch <-chan whatsmeow.QRChannelItem) {
	for item := range ch {
		switch item.Event {
		case whatsmeow.QRChannelEventCode:
			c.pushQR(item.Code)
			c.setState(WaitingQR)
		case whatsmeow.QRChannelSuccess.Event:
			c.setState(Connecting)
		case whatsmeow.QRChannelEventError:
			c.log.Warn().Err(item.Error).Msg("pairing failed")
			c.setState(Disconnected)
		default: // timeout, client outdated, scanned without multidevice, ...
			c.log.Warn().Str("event", item.Event).Msg("pairing ended")
			c.setState(Disconnected)
		}
	}
}

func (c *Client) releaseLoop(ctx context.Context) {
	defer c.looping.Store(false)
	t := time.NewTicker(releaseInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if p := c.pipeline(); p != nil {
				p.ReleaseHeld(ctx)
			}
		}
	}
}

// handle is the whatsmeow event handler. Every message goes through the Pipeline; with no
// pipeline set, messages are dropped (fail closed).
func (c *Client) handle(evt any) {
	ctx := c.ctx()
	switch e := evt.(type) {
	case *events.Message:
		p := c.pipeline()
		if p == nil {
			return
		}
		if ev, ok := Normalize(e); ok {
			p.Ingest(ctx, ev, e.Info.Chat)
		}
	case *events.HistorySync:
		p, cli := c.pipeline(), c.current()
		if p == nil || cli == nil {
			return
		}
		counts := p.IngestHistory(ctx, e.Data, cli.ParseWebMessage)
		c.historyFilled(ctx, e.Data, counts)
	case *events.Connected:
		c.net.connected()
		c.setState(Connected)
		if p := c.pipeline(); p != nil {
			go p.ReleaseHeld(ctx)
		}
	case *events.PairSuccess:
		c.setState(Connecting)
	case *events.Disconnected:
		if c.State() != LoggedOut {
			c.setState(Disconnected)
		}
	case *events.KeepAliveTimeout:
		if e.ErrorCount >= keepAliveMaxErrors {
			c.log.Warn().Int("missed", e.ErrorCount).Msg("connection does not answer; reconnecting")
			c.net.drop()
		}
	case *events.StreamReplaced:
		c.log.Warn().Msg("stream replaced by another client")
		c.setState(Disconnected)
	case *events.LoggedOut:
		// whatsmeow deletes the device store itself on LoggedOut; Start creates a new device.
		c.log.Warn().Str("reason", e.Reason.String()).Msg("logged out")
		c.setState(LoggedOut)
	case *events.TemporaryBan:
		c.log.Error().Str("ban", e.String()).Msg("temporary ban")
		c.setState(Disconnected)
	case *events.ConnectFailure:
		c.log.Error().Str("reason", e.Reason.String()).Msg("connect failure")
		if c.State() != LoggedOut {
			c.setState(Disconnected)
		}
	case *events.ClientOutdated:
		c.log.Error().Msg("client outdated")
		c.setState(Disconnected)
	}
}

// Logout unlinks this device. If the server request fails the session is still wiped locally.
func (c *Client) Logout(ctx context.Context) error {
	cli := c.current()
	if cli == nil {
		return ErrNotConnected
	}
	if err := cli.Logout(ctx); err != nil {
		c.log.Warn().Err(err).Msg("remote logout failed; wiping local session")
		cli.Disconnect()
		if !cli.Store.Deleted {
			if derr := cli.Store.Delete(ctx); derr != nil {
				return errors.Join(err, derr)
			}
		}
	}
	c.setState(LoggedOut)
	return nil
}

// Resolver returns the LID resolver for the gate: app.db lid_map first, then whatsmeow's
// LID store; whatsmeow hits are written back to lid_map.
func (c *Client) Resolver() gate.LIDResolver { return lidChain{c} }

type lidChain struct{ c *Client }

func (l lidChain) PNForLID(ctx context.Context, lid types.JID) (types.JID, error) {
	lid = lid.ToNonAD()
	if pn, ok, err := l.c.db.PNForLID(ctx, lid.String()); err != nil {
		return types.JID{}, err
	} else if ok {
		return types.ParseJID(pn)
	}
	cli := l.c.current()
	if cli == nil || cli.Store == nil || cli.Store.LIDs == nil {
		return types.JID{}, gate.ErrUnknownLID
	}
	pn, err := cli.Store.LIDs.GetPNForLID(ctx, lid)
	if err != nil {
		return types.JID{}, err
	}
	pn = pn.ToNonAD()
	if pn.IsEmpty() || pn.Server != types.DefaultUserServer {
		return types.JID{}, gate.ErrUnknownLID
	}
	if err := l.c.db.PutLIDMapping(ctx, lid.String(), pn.String()); err != nil {
		l.c.log.Warn().Err(err).Msg("lid_map write-back failed")
	}
	return pn, nil
}

// chatName resolves a display name for an allowed chat (groups cached for 10 minutes,
// contacts from whatsmeow's local contact store). Empty if unknown.
func (c *Client) chatName(ctx context.Context, chat types.JID) string {
	cli := c.current()
	if cli == nil {
		return ""
	}
	switch chat.Server {
	case types.GroupServer:
		c.nmu.Lock()
		cn, ok := c.names[chat]
		c.nmu.Unlock()
		if ok && time.Since(cn.at) < nameTTL {
			return cn.name
		}
		tctx, cancel := context.WithTimeout(ctx, waTimeout)
		defer cancel()
		name := ""
		if gi, err := cli.GetGroupInfo(tctx, chat); err == nil && gi != nil {
			name = gi.Name
		}
		c.nmu.Lock()
		c.names[chat] = cachedName{name, time.Now()}
		c.nmu.Unlock()
		return name
	case types.DefaultUserServer, types.HiddenUserServer:
		ci, err := cli.Store.Contacts.GetContact(ctx, chat)
		if err != nil || !ci.Found {
			return ""
		}
		for _, n := range []string{ci.FullName, ci.PushName, ci.BusinessName} {
			if n != "" {
				return n
			}
		}
	}
	return ""
}

// Groups lists all joined groups. For the local UI's chat picker only: this is NOT
// gate-filtered and must never be exposed to agents.
func (c *Client) Groups(ctx context.Context) ([]GroupInfo, error) {
	cli := c.current()
	if cli == nil {
		return nil, ErrNotConnected
	}
	gs, err := cli.GetJoinedGroups(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]GroupInfo, 0, len(gs))
	for _, g := range gs {
		out = append(out, GroupInfo{JID: g.JID.ToNonAD().String(), Name: g.Name, Participants: len(g.Participants)})
	}
	return out, nil
}

// phoneDigits returns the digits of an international number, country code first. Separators and
// invisible formatting characters (pasted numbers often carry direction marks) are ignored.
//
// A number that may lack its country code is ErrBadNumber: read as international it would be
// someone else's. That is any number starting with 0, and one of 10 digits or fewer without "+"
// (a Turkish 5xx number would become a Brazilian or Cuban one).
func phoneDigits(s string) (string, error) {
	var b strings.Builder
	plus := false
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '+' && !plus && b.Len() == 0:
			plus = true
		case r == '(' || r == ')' || r == '.' || unicode.IsSpace(r) || unicode.In(r, unicode.Cf, unicode.Zs, unicode.Pd):
		default:
			return "", ErrBadNumber
		}
	}
	d := b.String()
	if len(d) < 6 || len(d) > 15 || d[0] == '0' || (!plus && len(d) <= 10) {
		return "", ErrBadNumber
	}
	return d, nil
}

// CheckNumber looks up an international number (see phoneDigits) and returns its phone-number
// JID. ErrNotOnWhatsApp if unregistered. A known LID mapping is recorded in lid_map.
func (c *Client) CheckNumber(ctx context.Context, e164 string) (types.JID, error) {
	cli := c.current()
	if cli == nil {
		return types.JID{}, ErrNotConnected
	}
	digits, err := phoneDigits(e164)
	if err != nil {
		return types.JID{}, err
	}
	resp, err := cli.IsOnWhatsApp(ctx, []string{"+" + digits})
	if err != nil {
		return types.JID{}, err
	}
	for _, r := range resp {
		if !r.IsIn {
			continue
		}
		pn := r.PhoneNumber.ToNonAD()
		if pn.Server != types.DefaultUserServer {
			pn = r.JID.ToNonAD()
		}
		if pn.Server != types.DefaultUserServer {
			pn = types.NewJID(digits, types.DefaultUserServer)
		}
		lid := r.JID.ToNonAD()
		if lid.Server != types.HiddenUserServer {
			lid, _ = cli.Store.LIDs.GetLIDForPN(ctx, pn)
			lid = lid.ToNonAD()
		}
		if lid.Server == types.HiddenUserServer && lid.User != "" {
			if err := c.db.PutLIDMapping(ctx, lid.String(), pn.String()); err != nil {
				c.log.Warn().Err(err).Msg("lid_map write failed")
			} else if p := c.pipeline(); p != nil {
				go p.ReleaseHeld(c.ctx())
			}
		}
		return pn, nil
	}
	return types.JID{}, ErrNotOnWhatsApp
}

// DownloadMedia downloads ev's media into mediaDir/<chat>/<id>.<ext> (dirs 0700, file 0600)
// and records the path with store.SetMediaPath. If the message was revoked meanwhile the file
// is removed again. The caller must have checked that ev.Chat is allowed.
func (c *Client) DownloadMedia(ctx context.Context, ev model.Event, mediaDir string) (string, error) {
	cli := c.current()
	if cli == nil {
		return "", ErrNotConnected
	}
	if ev.Revoked || ev.Media == nil || len(ev.Media.Raw) == 0 {
		return "", ErrNoMedia
	}
	sub, err := UnmarshalMedia(ev.Media.Kind, ev.Media.Raw)
	if err != nil {
		return "", err
	}
	data, err := cli.Download(ctx, sub)
	if err != nil {
		return "", fmt.Errorf("wa download: %w", err)
	}
	if err := os.MkdirAll(mediaDir, 0o700); err != nil {
		return "", err
	}
	dir := filepath.Join(mediaDir, SanitizeName(ev.Chat))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	_ = os.Chmod(dir, 0o700)
	path := filepath.Join(dir, SanitizeName(ev.ID)+extFor(ev.Media.Mime, ev.Media.Kind))
	if err := writeFile0600(path, data); err != nil {
		return "", err
	}
	if err := c.db.SetMediaPath(ctx, ev.Chat, ev.ID, path); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

// writeFile0600 writes atomically via a temp file in the same directory.
func writeFile0600(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".dl-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(name)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// SanitizeName maps s to a safe single path component: every byte outside [A-Za-z0-9._@-]
// becomes '_', the result is at most 128 bytes, and "", "." and ".." become "_".
func SanitizeName(s string) string {
	b := []byte(s)
	if len(b) > 128 {
		b = b[:128]
	}
	for i, ch := range b {
		ok := ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' ||
			ch == '.' || ch == '_' || ch == '@' || ch == '-'
		if !ok {
			b[i] = '_'
		}
	}
	out := string(b)
	if out == "" || out == "." || out == ".." {
		return "_"
	}
	return out
}

var extByMime = map[string]string{
	"image/jpeg": ".jpg", "image/png": ".png", "image/webp": ".webp", "image/gif": ".gif",
	"video/mp4": ".mp4", "video/3gpp": ".3gp", "video/quicktime": ".mov",
	"audio/ogg": ".ogg", "audio/mpeg": ".mp3", "audio/mp4": ".m4a", "audio/aac": ".aac", "audio/amr": ".amr",
	"application/pdf": ".pdf", "text/plain": ".txt", "application/zip": ".zip",
	"application/msword": ".doc", "application/vnd.ms-excel": ".xls",
	"application/vnd.openxmlformats-officedocument.wordprocessingml.document":   ".docx",
	"application/vnd.openxmlformats-officedocument.spreadsheetml.sheet":         ".xlsx",
	"application/vnd.openxmlformats-officedocument.presentationml.presentation": ".pptx",
}

func extFor(mimeType, kind string) string {
	if mt, _, err := mime.ParseMediaType(mimeType); err == nil {
		if e, ok := extByMime[strings.ToLower(mt)]; ok {
			return e
		}
	}
	switch kind {
	case "sticker":
		return ".webp"
	case "voice":
		return ".ogg"
	}
	return ".bin"
}

// Paired reports whether a device session is stored (a previous QR pairing that was not
// logged out), so Start can connect without a new QR code.
func (c *Client) Paired() bool {
	cli := c.current()
	return cli != nil && cli.Store != nil && cli.Store.ID != nil && !cli.Store.Deleted
}

// OwnPhone returns the user's own phone number (digits, no "+") of the paired device, or ""
// when unpaired. For the local UI only.
func (c *Client) OwnPhone() string {
	if !c.Paired() {
		return ""
	}
	return c.current().Store.ID.User
}

// ContactName is the locally known name of a contact (address book name, push
// name or business name), or "" if unknown. Only for the local UI.
func (c *Client) ContactName(ctx context.Context, jid types.JID) string {
	if jid.Server != types.DefaultUserServer && jid.Server != types.HiddenUserServer {
		return ""
	}
	return c.chatName(ctx, jid.ToNonAD())
}
