package wa

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/gate"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/histfill"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func TestSanitizeName(t *testing.T) {
	cases := map[string]string{
		"905551112233@s.whatsapp.net": "905551112233@s.whatsapp.net",
		"120363-1@g.us":               "120363-1@g.us",
		"3EB0ABC_def":                 "3EB0ABC_def",
		"../../etc/passwd":            ".._.._etc_passwd",
		"a/b\\c":                      "a_b_c",
		"":                            "_",
		".":                           "_",
		"..":                          "_",
		"x\x00y":                      "x_y",
		"ğüş id":                      "_______id",
	}
	for in, want := range cases {
		if got := SanitizeName(in); got != want {
			t.Errorf("SanitizeName(%q)=%q want %q", in, got, want)
		}
		if strings.ContainsAny(SanitizeName(in), "/\\\x00") {
			t.Errorf("separator survived in %q", in)
		}
	}
	if got := SanitizeName(strings.Repeat("a", 500)); len(got) != 128 {
		t.Fatalf("len=%d", len(got))
	}
}

func TestExtFor(t *testing.T) {
	cases := []struct{ mime, kind, want string }{
		{"image/jpeg", "image", ".jpg"},
		{"audio/ogg; codecs=opus", "voice", ".ogg"},
		{"", "sticker", ".webp"},
		{"application/x-evil/../", "document", ".bin"},
		{"APPLICATION/PDF", "document", ".pdf"},
	}
	for _, c := range cases {
		if got := extFor(c.mime, c.kind); got != c.want {
			t.Errorf("extFor(%q,%q)=%q want %q", c.mime, c.kind, got, c.want)
		}
	}
}

func TestStateString(t *testing.T) {
	for s, want := range map[State]string{Disconnected: "disconnected", Connecting: "connecting", WaitingQR: "waiting_qr", Connected: "connected", LoggedOut: "logged_out", State(99): "unknown"} {
		if s.String() != want {
			t.Errorf("%d: %q", s, s.String())
		}
	}
}

// Open must create wa.db 0600 with the modernc "sqlite" driver and not connect.
func TestOpen_CreatesPrivateStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Pigeonhole")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(context.Background(), filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	waPath := filepath.Join(dir, "wa.db")
	c, err := Open(context.Background(), waPath, db, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	st, err := os.Stat(waPath)
	if err != nil || (runtime.GOOS != "windows" && st.Mode().Perm() != 0o600) {
		t.Fatalf("wa.db perm: %v %v", st, err)
	}
	if c.State() != Disconnected {
		t.Fatalf("state %v", c.State())
	}
	// unknown LID resolves to ErrUnknownLID through both layers
	lid := types.NewJID("123", types.HiddenUserServer)
	if _, err := c.Resolver().PNForLID(context.Background(), lid); !errors.Is(err, gate.ErrUnknownLID) {
		t.Fatalf("want ErrUnknownLID, got %v", err)
	}
	if err := db.PutLIDMapping(context.Background(), "123@lid", "905551112233@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	pn, err := c.Resolver().PNForLID(context.Background(), lid)
	if err != nil || pn.String() != "905551112233@s.whatsapp.net" {
		t.Fatalf("pn=%v err=%v", pn, err)
	}
}

func TestOwnPhone_UnpairedEmpty(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c, err := Open(context.Background(), filepath.Join(dir, "wa.db"), db, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if p := c.OwnPhone(); p != "" {
		t.Fatalf("unpaired OwnPhone=%q", p)
	}
	if c.Paired() {
		t.Fatal("unpaired client reports Paired")
	}
}

func TestRequestHistory_NotConnected(t *testing.T) {
	c := &Client{}
	if err := c.RequestHistory(context.Background(), types.NewJID("905", types.DefaultUserServer), nil, 50); !errors.Is(err, histfill.ErrNotConnected) {
		t.Fatal(err)
	}
	called := false
	c.OnHistoryFilled(func(context.Context, map[string]int) { called = true })
	c.historyFilled(context.Background(), &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_INITIAL_BOOTSTRAP.Enum()}, nil)
	if called {
		t.Fatal("only ON_DEMAND syncs are reported")
	}
	c.historyFilled(context.Background(), &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum()}, map[string]int{"x": 1})
	if !called {
		t.Fatal("ON_DEMAND not reported")
	}
}

// A session database upgraded by a newer whatsmeow is reported like a newer app.db, with the
// version that last used the data.
func TestOpen_NewerSessionStore(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.SaveAppVersion(ctx, "0.0.9"); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "wa.db")
	c, err := Open(ctx, p, db, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
	raw, err := sql.Open("sqlite", store.FileURI(p))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`UPDATE whatsmeow_version SET version=9999, compat=9999`); err != nil {
		t.Fatal(err)
	}
	raw.Close()
	_, err = Open(ctx, p, db, zerolog.Nop())
	var newer *store.NewerDataError
	if !errors.As(err, &newer) || newer.AppVersion != "0.0.9" {
		t.Fatalf("got %v", err)
	}
}
