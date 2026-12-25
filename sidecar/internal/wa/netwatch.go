package wa

import (
	"context"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/rs/zerolog"
)

const (
	netPollInterval = 2 * time.Second
	// Wait between failed reconnects: grows by reconnectStep per failure up to reconnectMax.
	reconnectStep = 2 * time.Second
	reconnectMax  = time.Minute
	// keepAliveMaxErrors unanswered keepalives in a row (sent every 20-30 s) mean the link is
	// dead. whatsmeow itself gives up only after 3 minutes.
	keepAliveMaxErrors = 2
)

type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// netWatch makes the WhatsApp connection follow network changes. It knows the open sockets and
// the addresses of this machine: a socket whose local address is gone can never receive anything
// again, so it is closed, which makes whatsmeow reconnect at once instead of waiting for its
// keepalives to fail. A new address also ends the wait between two reconnect attempts.
//
// Addresses are polled, because that works the same on macOS and Windows without cgo.
type netWatch struct {
	log   zerolog.Logger
	addrs func() ([]net.Addr, error)
	dialF dialFunc

	mu       sync.Mutex
	known    map[netip.Addr]bool // usable addresses at the last poll; nil before the first
	conns    map[*watchedConn]struct{}
	dials    map[*context.CancelFunc]struct{}
	changed  chan struct{} // closed and replaced when a usable address appears or changes
	pending  bool          // such a change came after the last connection attempt began
	failures int
	waiting  int
}

func newNetWatch(log zerolog.Logger) *netWatch {
	return &netWatch{
		log:     log,
		addrs:   net.InterfaceAddrs,
		dialF:   (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		conns:   map[*watchedConn]struct{}{},
		dials:   map[*context.CancelFunc]struct{}{},
		changed: make(chan struct{}),
	}
}

// httpClient is whatsmeow's default websocket client, except that its sockets are watched.
func (n *netWatch) httpClient() *http.Client {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DialContext = n.dial
	return &http.Client{Transport: tr}
}

// watchedConn leaves the watch list when it is closed.
type watchedConn struct {
	net.Conn
	n *netWatch
}

func (w *watchedConn) Close() error {
	w.n.mu.Lock()
	delete(w.n.conns, w)
	w.n.mu.Unlock()
	return w.Conn.Close()
}

func (n *netWatch) dial(ctx context.Context, network, addr string) (net.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	n.mu.Lock()
	n.pending = false
	n.dials[&cancel] = struct{}{}
	n.mu.Unlock()

	conn, err := n.dialF(ctx, network, addr)

	n.mu.Lock()
	defer n.mu.Unlock()
	delete(n.dials, &cancel)
	if err != nil {
		return nil, err
	}
	w := &watchedConn{Conn: conn, n: n}
	n.conns[w] = struct{}{}
	return w, nil
}

// run polls until ctx is done.
func (n *netWatch) run(ctx context.Context) {
	t := time.NewTicker(netPollInterval)
	defer t.Stop()
	for {
		n.poll()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (n *netWatch) poll() {
	list, err := n.addrs()
	if err != nil {
		n.log.Debug().Err(err).Msg("reading network addresses failed")
		return
	}
	all, usable := map[netip.Addr]bool{}, map[netip.Addr]bool{}
	for _, a := range list {
		ip, ok := addrIP(a)
		if !ok {
			continue
		}
		all[ip] = true
		if !ip.IsLoopback() && !ip.IsLinkLocalUnicast() {
			usable[ip] = true
		}
	}

	n.mu.Lock()
	changed := n.known != nil && !maps.Equal(n.known, usable)
	n.known = usable
	if changed {
		for cancel := range n.dials { // may hang on the old network until its timeout
			(*cancel)()
		}
		if len(usable) > 0 {
			n.pending = true
			close(n.changed)
			n.changed = make(chan struct{})
		}
	}
	var dead []*watchedConn
	for w := range n.conns {
		// Checked at every poll: a dial may finish just after its address went away.
		if ip, ok := addrIP(w.LocalAddr()); ok && !all[ip] {
			dead = append(dead, w)
		}
	}
	n.mu.Unlock()

	if changed {
		n.log.Info().Bool("online", len(usable) > 0).Int("dropped", len(dead)).Msg("network changed")
	}
	for _, w := range dead {
		_ = w.Close()
	}
}

// drop closes every open socket, so that whatsmeow reconnects.
func (n *netWatch) drop() {
	n.mu.Lock()
	open := make([]*watchedConn, 0, len(n.conns))
	for w := range n.conns {
		open = append(open, w)
	}
	n.mu.Unlock()
	for _, w := range open {
		_ = w.Close()
	}
}

// connected restarts the reconnect waits from the shortest one.
func (n *netWatch) connected() {
	n.mu.Lock()
	n.failures = 0
	n.mu.Unlock()
}

// retrying reports whether a reconnect loop is between two attempts.
func (n *netWatch) retrying() bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.waiting > 0
}

// backoff waits before the next reconnect attempt, but not longer than until the network changes.
// It returns false if ctx is done.
func (n *netWatch) backoff(ctx context.Context) bool {
	n.mu.Lock()
	if n.pending {
		n.pending = false
		n.failures = 0
		n.mu.Unlock()
		return ctx.Err() == nil
	}
	n.failures++
	wait := min(time.Duration(n.failures)*reconnectStep, reconnectMax)
	changed := n.changed
	n.waiting++
	n.mu.Unlock()

	t := time.NewTimer(wait)
	defer t.Stop()
	ok, now := true, false
	select {
	case <-ctx.Done():
		ok = false
	case <-changed:
		now = true
	case <-t.C:
	}

	n.mu.Lock()
	n.waiting--
	if now {
		n.pending = false
		n.failures = 0
	}
	n.mu.Unlock()
	return ok
}

// addrIP is the IP of an interface or socket address, comparable between the two.
func addrIP(a net.Addr) (netip.Addr, bool) {
	var ip net.IP
	switch a := a.(type) {
	case *net.IPNet:
		ip = a.IP
	case *net.IPAddr:
		ip = a.IP
	case *net.TCPAddr:
		ip = a.IP
	}
	addr, ok := netip.AddrFromSlice(ip)
	return addr.Unmap(), ok
}
