package wa

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

// fakeAddrs stands in for the addresses of this machine.
type fakeAddrs struct {
	mu  sync.Mutex
	ips []string
}

func (f *fakeAddrs) set(ips ...string) {
	f.mu.Lock()
	f.ips = ips
	f.mu.Unlock()
}

func (f *fakeAddrs) get() ([]net.Addr, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []net.Addr
	for _, ip := range f.ips {
		out = append(out, &net.IPNet{IP: net.ParseIP(ip), Mask: net.CIDRMask(24, 32)})
	}
	return out, nil
}

// addrConn is a connection that claims a local address.
type addrConn struct {
	net.Conn
	local string
}

func (c addrConn) LocalAddr() net.Addr { return &net.TCPAddr{IP: net.ParseIP(c.local), Port: 1} }

func testWatch(t *testing.T, local string, ips ...string) (*netWatch, *fakeAddrs) {
	t.Helper()
	a := &fakeAddrs{}
	a.set(ips...)
	n := newNetWatch(zerolog.Nop())
	n.addrs = a.get
	n.dialF = func(context.Context, string, string) (net.Conn, error) {
		c, s := net.Pipe()
		t.Cleanup(func() { c.Close(); s.Close() })
		return addrConn{c, local}, nil
	}
	n.poll()
	return n, a
}

func isClosed(c net.Conn) bool {
	_ = c.SetReadDeadline(time.Now().Add(20 * time.Millisecond))
	_, err := c.Read(make([]byte, 1))
	return errors.Is(err, io.ErrClosedPipe)
}

func TestNetWatch_ClosesOnlySocketsWithoutAddress(t *testing.T) {
	n, a := testWatch(t, "10.74.0.5", "127.0.0.1", "10.74.0.5")
	conn, err := n.dial(context.Background(), "tcp", "x:443")
	if err != nil {
		t.Fatal(err)
	}
	a.set("127.0.0.1", "10.74.0.5", "192.168.1.20") // a second network: the socket still works
	n.poll()
	if isClosed(conn) {
		t.Fatal("closed a socket whose address is still there")
	}
	a.set("127.0.0.1", "192.168.1.20")
	n.poll()
	if !isClosed(conn) {
		t.Fatal("socket of the lost network left open")
	}
	if len(n.conns) != 0 {
		t.Fatalf("%d sockets still watched", len(n.conns))
	}
}

func TestNetWatch_ChangeCancelsHangingDial(t *testing.T) {
	n, a := testWatch(t, "", "10.74.0.5")
	started := make(chan struct{})
	n.dialF = func(ctx context.Context, _, _ string) (net.Conn, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	done := make(chan error, 1)
	go func() {
		_, err := n.dial(context.Background(), "tcp", "x:443")
		done <- err
	}()
	<-started
	a.set("192.168.1.20")
	n.poll()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("no error")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("dial still hangs")
	}
	// The change came during the attempt, so the next one starts at once, but only that one.
	start := time.Now()
	if !n.backoff(context.Background()) || time.Since(start) > reconnectStep/2 {
		t.Fatalf("waited %v", time.Since(start))
	}
	if n.pending {
		t.Fatal("change used twice")
	}
}

func TestNetWatch_BackoffEndsOnNewNetworkOrStop(t *testing.T) {
	n, a := testWatch(t, "", "10.74.0.5")
	n.failures = 100
	wait := func(ctx context.Context) chan bool {
		ch := make(chan bool, 1)
		go func() { ch <- n.backoff(ctx) }()
		for !n.retrying() {
			time.Sleep(time.Millisecond)
		}
		return ch
	}
	ch := wait(context.Background())
	a.set("127.0.0.1") // offline: nothing to retry on
	n.poll()
	a.set("127.0.0.1", "169.254.3.4") // no DHCP answer yet
	n.poll()
	select {
	case <-ch:
		t.Fatal("retried without a network")
	case <-time.After(50 * time.Millisecond):
	}
	a.set("127.0.0.1", "192.168.1.20")
	n.poll()
	select {
	case ok := <-ch:
		if !ok || n.failures != 0 {
			t.Fatalf("ok=%v failures=%d", ok, n.failures)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("still waiting after the network came back")
	}

	n.failures = 100
	ctx, cancel := context.WithCancel(context.Background())
	ch = wait(ctx)
	cancel()
	if <-ch {
		t.Fatal("goes on after stop")
	}
}

func testClient(t *testing.T) *Client {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c, err := Open(context.Background(), filepath.Join(dir, "wa.db"), db, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// Through whatsmeow's real reconnect loop: started offline, it keeps trying, and a new network
// starts the next attempt at once.
func TestStart_OfflineRetriesWhenNetworkComes(t *testing.T) {
	c := testClient(t)
	id := types.NewJID("15550100", types.DefaultUserServer)
	c.cli.Store.ID = &id
	a := &fakeAddrs{}
	a.set("127.0.0.1")
	dials := make(chan struct{}, 100)
	c.net.addrs = a.get
	c.net.dialF = func(context.Context, string, string) (net.Conn, error) {
		dials <- struct{}{}
		return nil, &net.OpError{Op: "dial", Net: "tcp", Err: syscall.EADDRNOTAVAIL}
	}
	c.net.poll()
	c.net.failures = 100 // offline for long: the next wait is a minute

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := c.Start(ctx); err != nil {
		t.Fatalf("Start gave up: %v", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !c.net.retrying() {
		if time.Now().After(deadline) {
			t.Fatal("no reconnect loop")
		}
		time.Sleep(time.Millisecond)
	}
	for len(dials) > 0 {
		<-dials
	}
	a.set("127.0.0.1", "192.168.1.20")
	c.net.poll()
	select {
	case <-dials:
	case <-time.After(5 * time.Second):
		t.Fatal("no attempt after the network came")
	}
}

func TestKeepAliveTimeout_DropsConnectionOnSecondMiss(t *testing.T) {
	c := testClient(t)
	c.net, _ = testWatch(t, "10.74.0.5", "10.74.0.5")
	conn, err := c.net.dial(context.Background(), "tcp", "x:443")
	if err != nil {
		t.Fatal(err)
	}
	c.handle(&events.KeepAliveTimeout{ErrorCount: 1})
	if isClosed(conn) {
		t.Fatal("dropped after one miss")
	}
	c.handle(&events.KeepAliveTimeout{ErrorCount: 2})
	if !isClosed(conn) {
		t.Fatal("kept after two misses")
	}
}
