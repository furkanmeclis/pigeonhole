package media

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func setup(t *testing.T) (root, outbox string) {
	t.Helper()
	root = t.TempDir()
	outbox = filepath.Join(root, "outbox")
	if err := os.Mkdir(outbox, 0o700); err != nil {
		t.Fatal(err)
	}
	return
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestResolve_InsideOK(t *testing.T) {
	_, outbox := setup(t)
	f := filepath.Join(outbox, "a.png")
	write(t, f, "x")
	got, err := Resolve(outbox, f)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(f)
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
}

func TestResolve_RelativeInsideOK(t *testing.T) {
	_, outbox := setup(t)
	write(t, filepath.Join(outbox, "a.txt"), "x")
	if _, err := Resolve(outbox, "a.txt"); err != nil {
		t.Fatal(err)
	}
}

func TestResolve_DotDotRejected(t *testing.T) {
	root, outbox := setup(t)
	write(t, filepath.Join(root, "secret"), "s")
	for _, p := range []string{"../secret", filepath.Join(outbox, "..", "secret")} {
		if _, err := Resolve(outbox, p); !errors.Is(err, ErrOutsideOutbox) {
			t.Fatalf("%q: got %v", p, err)
		}
	}
}

func TestResolve_SymlinkOutsideRejected(t *testing.T) {
	root, outbox := setup(t)
	write(t, filepath.Join(root, "secret"), "s")
	link := filepath.Join(outbox, "l")
	if err := os.Symlink(filepath.Join(root, "secret"), link); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(outbox, link); !errors.Is(err, ErrOutsideOutbox) {
		t.Fatalf("got %v", err)
	}
}

func TestResolve_AbsoluteOutsideRejected(t *testing.T) {
	root, outbox := setup(t)
	write(t, filepath.Join(root, "secret"), "s")
	if _, err := Resolve(outbox, filepath.Join(root, "secret")); !errors.Is(err, ErrOutsideOutbox) {
		t.Fatalf("got %v", err)
	}
	hosts := "/etc/hosts"
	if runtime.GOOS == "windows" {
		hosts = filepath.Join(os.Getenv("SystemRoot"), "System32", "drivers", "etc", "hosts")
	}
	if _, err := Resolve(outbox, hosts); !errors.Is(err, ErrOutsideOutbox) {
		t.Fatalf("got %v", err)
	}
}

func TestResolve_NotFound(t *testing.T) {
	_, outbox := setup(t)
	if _, err := Resolve(outbox, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestResolve_DirectoryRejected(t *testing.T) {
	_, outbox := setup(t)
	if err := os.Mkdir(filepath.Join(outbox, "d"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(outbox, "d"); !errors.Is(err, ErrNotRegular) {
		t.Fatalf("got %v", err)
	}
	if _, err := Resolve(outbox, "."); !errors.Is(err, ErrOutsideOutbox) && !errors.Is(err, ErrNotRegular) {
		t.Fatalf("outbox itself: got %v", err)
	}
}

func TestResolve_TooLarge(t *testing.T) {
	_, outbox := setup(t)
	f := filepath.Join(outbox, "big")
	fh, err := os.Create(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := fh.Truncate(MaxBytes + 1); err != nil {
		t.Fatal(err)
	}
	fh.Close()
	if _, err := Resolve(outbox, "big"); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestResolve_PrefixSiblingRejected(t *testing.T) {
	root, outbox := setup(t)
	evil := filepath.Join(root, "outbox-evil")
	if err := os.Mkdir(evil, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(evil, "f"), "x")
	if _, err := Resolve(outbox, filepath.Join(evil, "f")); !errors.Is(err, ErrOutsideOutbox) {
		t.Fatalf("got %v", err)
	}
}

func TestOpen_OK(t *testing.T) {
	_, outbox := setup(t)
	write(t, filepath.Join(outbox, "a"), "hello")
	f, n, err := Open(outbox, "a")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if n != 5 {
		t.Fatalf("size %d", n)
	}
}

func TestOpen_SymlinkSwappedRejected(t *testing.T) {
	root, outbox := setup(t)
	write(t, filepath.Join(root, "secret"), "s")
	p := filepath.Join(outbox, "a")
	write(t, p, "ok")
	real, err := Resolve(outbox, "a")
	if err != nil {
		t.Fatal(err)
	}
	// swap after check
	os.Remove(real)
	if err := os.Symlink(filepath.Join(root, "secret"), real); err != nil {
		t.Fatal(err)
	}
	// Open re-resolves, so the swapped symlink must be rejected either way.
	if f, _, err := Open(outbox, "a"); err == nil {
		f.Close()
		t.Fatal("expected failure")
	}
	// O_NOFOLLOW path directly
	if f, err := openNoFollow(real); err == nil {
		f.Close()
		t.Fatal("openNoFollow followed symlink")
	}
}

func TestDecodeInline_TooLarge(t *testing.T) {
	big := strings.Repeat("A", 23_000_000)
	if _, err := DecodeInline(big); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
	// decoded just over limit, encoded length under pre-check slack
	raw := make([]byte, MaxBytes+1)
	if _, err := DecodeInline(base64.StdEncoding.EncodeToString(raw)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestDecodeInline_OKAndEmpty(t *testing.T) {
	b, err := DecodeInline(base64.StdEncoding.EncodeToString([]byte("hi")))
	if err != nil || string(b) != "hi" {
		t.Fatalf("%q %v", b, err)
	}
	if _, err := DecodeInline(""); err == nil {
		t.Fatal("empty should error")
	}
	if _, err := DecodeInline("!!!notb64"); err == nil {
		t.Fatal("garbage should error")
	}
}

func TestDecodeInline_DataURL(t *testing.T) {
	b, err := DecodeInline("data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("hi")))
	if err != nil || string(b) != "hi" {
		t.Fatalf("%q %v", b, err)
	}
}

func TestDecodeInline_URLEncodingNoPad(t *testing.T) {
	raw := []byte{0xfb, 0xff, 0xfe, 0x01}
	for _, enc := range []string{
		base64.RawURLEncoding.EncodeToString(raw),
		base64.URLEncoding.EncodeToString(raw),
		base64.RawStdEncoding.EncodeToString(raw),
	} {
		b, err := DecodeInline(enc)
		if err != nil || string(b) != string(raw) {
			t.Fatalf("%s: %v %v", enc, b, err)
		}
	}
}

func TestDetect_Kinds(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00")
	webp := append([]byte("RIFF\x24\x00\x00\x00WEBPVP8 "), make([]byte, 20)...)
	mp4 := append([]byte("\x00\x00\x00\x18ftypmp42\x00\x00\x00\x00mp42isom"), make([]byte, 16)...)
	ogg := append([]byte("OggS\x00\x02"), make([]byte, 40)...)
	pdf := []byte("%PDF-1.4\n1 0 obj")
	cases := []struct {
		name, file, kind string
		data             []byte
	}{
		{"png", "a.png", "image", png},
		{"webp", "a.webp", "sticker", webp},
		{"mp4", "a.mp4", "video", mp4},
		{"ogg", "a.ogg", "audio", ogg},
		{"pdf", "a.pdf", "document", pdf},
		{"txt", "a.txt", "document", []byte("hello")},
	}
	for _, c := range cases {
		k, m := Detect(c.data, c.file)
		if k != c.kind {
			t.Errorf("%s: kind %q mime %q want %q", c.name, k, m, c.kind)
		}
	}
	if _, m := Detect(ogg, "a.ogg"); m != "audio/ogg; codecs=opus" {
		t.Errorf("ogg mime %q", m)
	}
	if _, m := Detect([]byte{1, 2, 3, 0, 0, 9}, "a.csv"); !strings.HasPrefix(m, "text/csv") {
		t.Errorf("csv ext refine: %q", m)
	}
}

func TestResolve_HardLinkRejected(t *testing.T) {
	root, outbox := setup(t)
	write(t, filepath.Join(root, "secret"), "s")
	if err := os.Link(filepath.Join(root, "secret"), filepath.Join(outbox, "h")); err != nil {
		t.Skip("hardlink unsupported:", err)
	}
	// Windows reports the link count only on an open handle: Open rejects it, Resolve cannot.
	if _, err := Resolve(outbox, "h"); runtime.GOOS != "windows" && !errors.Is(err, ErrHardLink) {
		t.Fatalf("got %v", err)
	}
	if f, _, err := Open(outbox, "h"); !errors.Is(err, ErrHardLink) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("open got %v", err)
	}
}

func TestOpen_RejectsOutsideOversize(t *testing.T) {
	root, outbox := setup(t)
	write(t, filepath.Join(root, "secret"), "s")
	if f, _, err := Open(outbox, filepath.Join(root, "secret")); !errors.Is(err, ErrOutsideOutbox) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("outside: %v", err)
	}
	fh, _ := os.Create(filepath.Join(outbox, "big"))
	fh.Truncate(MaxBytes + 1)
	fh.Close()
	if f, _, err := Open(outbox, "big"); !errors.Is(err, ErrTooLarge) {
		if f != nil {
			f.Close()
		}
		t.Fatalf("big: %v", err)
	}
}

func TestResolve_NULAndTilde(t *testing.T) {
	_, outbox := setup(t)
	if _, err := Resolve(outbox, "a\x00b"); err == nil {
		t.Fatal("NUL accepted")
	}
	if _, err := Resolve(outbox, "~/x"); err == nil {
		t.Fatal("~ accepted")
	}
}

func TestResolve_OutboxIsSymlinkAndRelative(t *testing.T) {
	root, outbox := setup(t)
	write(t, filepath.Join(outbox, "a"), "x")
	link := filepath.Join(root, "ob-link")
	if err := os.Symlink(outbox, link); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve(link, "a"); err != nil {
		t.Fatalf("symlinked outbox: %v", err)
	}
	wd, _ := os.Getwd()
	defer os.Chdir(wd)
	if err := os.Chdir(root); err != nil {
		t.Fatal(err)
	}
	if _, err := Resolve("outbox", "a"); err != nil {
		t.Fatalf("relative outbox: %v", err)
	}
	if f, _, err := Open("outbox", "a"); err != nil {
		t.Fatalf("relative open: %v", err)
	} else {
		data, err := ReadAll(f, 1)
		f.Close()
		if err != nil || string(data) != "x" {
			t.Fatalf("ReadAll %q %v", data, err)
		}
	}
}

func TestReadAll_Oversize(t *testing.T) {
	f, err := os.Open("/dev/zero")
	if err != nil {
		t.Skip()
	}
	defer f.Close()
	if _, err := ReadAll(f, 1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("got %v", err)
	}
}

func TestDecodeInline_DataURLNoBase64(t *testing.T) {
	if _, err := DecodeInline("data:text/plain,hello"); err == nil {
		t.Fatal("expected error")
	}
}
