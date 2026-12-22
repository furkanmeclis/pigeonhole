package transcribe

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// withSearch points discovery at test directories only.
func withSearch(t *testing.T, dirs, brews []string) {
	t.Helper()
	oldDirs, oldBrew, oldLook := searchDirs, brewPaths, lookPath
	searchDirs, brewPaths = func() []string { return dirs }, brews
	lookPath = func(string) (string, error) { return "", errors.New("not in PATH") }
	t.Cleanup(func() { searchDirs, brewPaths, lookPath = oldDirs, oldBrew, oldLook })
}

func link(t *testing.T, dir, name, target string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.Symlink(target, p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDiscover_OrderConfiguredFirst(t *testing.T) {
	brewDir := t.TempDir()
	link(t, brewDir, "ffmpeg", fake(t, "fake-ffmpeg"))
	link(t, brewDir, "whisper-cli", fake(t, "fake-whisper-cli"))
	conf := t.TempDir()
	cf := link(t, conf, "my-ffmpeg", fake(t, "fake-ffmpeg"))
	withSearch(t, []string{brewDir}, nil)
	d := Discover(ctx, Runner{Home: fakeHome(t)}, "", cf)
	if !d.FFmpeg.Found || d.FFmpeg.Path != cf || d.FFmpeg.Version != "7.1-fake" {
		t.Fatalf("ffmpeg %+v", d.FFmpeg)
	}
	if !d.Whisper.Found || d.Whisper.Path != filepath.Join(brewDir, "whisper-cli") || d.Whisper.Version != "" {
		t.Fatalf("whisper %+v", d.Whisper)
	}
	if d.InstallCommand != "" {
		t.Fatalf("install %q", d.InstallCommand)
	}
	// a broken configured path falls back to the search dirs
	d = Discover(ctx, Runner{Home: fakeHome(t)}, "/nonexistent/whisper-cli", "")
	if d.Whisper.Path != filepath.Join(brewDir, "whisper-cli") || d.FFmpeg.Path != filepath.Join(brewDir, "ffmpeg") {
		t.Fatalf("fallback %+v", d)
	}
}

func TestDiscover_ProbeMustAnswer(t *testing.T) {
	dir := t.TempDir()
	// an executable that is not ffmpeg does not count
	link(t, dir, "ffmpeg", fake(t, "fake-say"))
	link(t, dir, "whisper-cli", fake(t, "fake-say"))
	withSearch(t, []string{dir}, nil)
	d := Discover(ctx, Runner{Home: fakeHome(t)}, "", "")
	if d.FFmpeg.Found || d.Whisper.Found {
		t.Fatalf("%+v", d)
	}
}

func TestDiscover_MissingBuildsInstallCommand(t *testing.T) {
	dir := t.TempDir()
	link(t, dir, "ffmpeg", fake(t, "fake-ffmpeg"))
	withSearch(t, []string{dir}, []string{filepath.Join(t.TempDir(), "brew")})
	d := Discover(ctx, Runner{Home: fakeHome(t)}, "", "")
	if d.Whisper.Found || !d.FFmpeg.Found || d.InstallCommand != "brew install whisper-cpp" || d.Brew {
		t.Fatalf("%+v", d)
	}
	withSearch(t, nil, nil)
	d = Discover(ctx, Runner{Home: fakeHome(t)}, "", "")
	if d.InstallCommand != "brew install whisper-cpp ffmpeg" || d.Brew {
		t.Fatalf("%+v", d)
	}
	bdir := t.TempDir()
	brew := filepath.Join(bdir, "brew")
	os.WriteFile(brew, []byte("#!/bin/sh\n"), 0o755)
	withSearch(t, nil, []string{"/nonexistent/brew", brew})
	if d = Discover(ctx, Runner{Home: fakeHome(t)}, "", ""); !d.Brew {
		t.Fatalf("brew not detected: %+v", d)
	}
}

func TestValidateBinary_RejectsDirAndNonExec(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	os.WriteFile(plain, []byte("x"), 0o644)
	exe := filepath.Join(dir, "exe"+exeSuffix)
	os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o700)
	ln := link(t, dir, "ln"+exeSuffix, exe)
	dangling := link(t, dir, "dangling", filepath.Join(dir, "missing"))
	for _, c := range []struct {
		path string
		ok   bool
	}{
		{dir, false}, {plain, false}, {"relative/exe", false}, {dangling, false}, {filepath.Join(dir, "missing"), false},
		{exe, true}, {ln, true},
	} {
		if err := ValidateBinary(c.path); (err == nil) != c.ok {
			t.Errorf("%s: err=%v want ok=%v", c.path, err, c.ok)
		}
	}
}
