// Package media validates outbox file paths and decodes inline media so an
// agent can never make the sidecar read arbitrary local files.
package media

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// MaxBytes is the maximum media size (file or decoded inline payload).
const MaxBytes = 16 << 20

var (
	ErrOutsideOutbox = errors.New("media: path outside outbox")
	ErrNotFound      = errors.New("media: file not found")
	ErrNotRegular    = errors.New("media: not a regular file")
	ErrTooLarge      = errors.New("media: too large (max 16 MB)")
	ErrHardLink      = errors.New("media: hard-linked files are not allowed")
)

// maxEncoded is the largest base64 string we even try to decode.
const maxEncoded = (MaxBytes*4+2)/3 + 4

// Resolve returns the symlink-free real path of path if, and only if, it is a
// regular file (<= MaxBytes) strictly inside outboxDir. path may be relative
// (joined to outboxDir) or absolute.
func Resolve(outboxDir, path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("%w: empty path", ErrNotFound)
	}
	if strings.ContainsRune(path, 0) || strings.ContainsRune(outboxDir, 0) {
		return "", fmt.Errorf("%w: NUL byte in path", ErrNotFound)
	}
	outboxAbs, err := filepath.Abs(outboxDir)
	if err != nil {
		return "", fmt.Errorf("%w: outbox dir: %v", ErrNotFound, err)
	}
	outboxDir = outboxAbs
	outboxReal, err := filepath.EvalSymlinks(outboxDir)
	if err != nil {
		return "", fmt.Errorf("%w: outbox dir: %v", ErrNotFound, err)
	}
	outboxReal = filepath.Clean(outboxReal)
	cand := path
	if !filepath.IsAbs(cand) {
		cand = filepath.Join(outboxDir, cand)
	}
	real, err := filepath.EvalSymlinks(cand)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// A non-existent path may still be a lexical escape; report that first.
			if c := filepath.Clean(cand); c != outboxReal && !strings.HasPrefix(c, outboxReal+string(os.PathSeparator)) {
				if oc := filepath.Clean(outboxDir); c != oc && !strings.HasPrefix(c, oc+string(os.PathSeparator)) {
					return "", ErrOutsideOutbox
				}
			}
			return "", fmt.Errorf("%w: %s", ErrNotFound, path)
		}
		return "", fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	real = filepath.Clean(real)
	if real == outboxReal || !strings.HasPrefix(real, outboxReal+string(os.PathSeparator)) {
		return "", ErrOutsideOutbox
	}
	st, err := os.Stat(real)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	if err := checkInfo(st); err != nil {
		return "", err
	}
	return real, nil
}

func checkInfo(st os.FileInfo) error {
	if !st.Mode().IsRegular() {
		return ErrNotRegular
	}
	if st.Size() > MaxBytes {
		return ErrTooLarge
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && uint64(sys.Nlink) > 1 {
		return ErrHardLink
	}
	return nil
}

// ReadAll reads the whole file, never more than MaxBytes.
func ReadAll(f *os.File, size int64) ([]byte, error) {
	if size > MaxBytes {
		return nil, ErrTooLarge
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
	return data, nil
}

func openNoFollow(p string) (*os.File, error) {
	return os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}

// Open resolves path inside outboxDir and opens it read-only with O_NOFOLLOW,
// then re-checks type and size on the open descriptor. Returns the file and
// its size. Caller must Close.
//
// Residual risk (TOCTOU): O_NOFOLLOW only guards the final path component. If
// someone with write access to the outbox swaps an intermediate *directory*
// for a symlink between Resolve and open, the open could land elsewhere. The
// outbox is user-owned (0700), and the agent has no write primitive into it,
// so this is accepted.
func Open(outboxDir, path string) (*os.File, int64, error) {
	real, err := Resolve(outboxDir, path)
	if err != nil {
		return nil, 0, err
	}
	f, err := openNoFollow(real)
	if err != nil {
		return nil, 0, fmt.Errorf("%w: %v", ErrNotFound, err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return nil, 0, err
	}
	if err := verifyFDPath(f, outboxDir); err != nil {
		f.Close()
		return nil, 0, err
	}
	if err := checkInfo(st); err != nil {
		f.Close()
		return nil, 0, err
	}
	return f, st.Size(), nil
}

// DecodeInline decodes std or URL base64 (padded or not), tolerating an
// optional "data:<mime>;base64," prefix and whitespace.
func DecodeInline(b64 string) ([]byte, error) {
	s := strings.TrimSpace(b64)
	if strings.HasPrefix(s, "data:") {
		i := strings.IndexByte(s, ',')
		if i < 0 || !strings.Contains(s[:i], ";base64") {
			return nil, errors.New("media: malformed data URL")
		}
		s = s[i+1:]
	}
	if len(s) > maxEncoded+len(s)/50 { // slack for line breaks
		return nil, ErrTooLarge
	}
	if strings.ContainsAny(s, " \r\n\t") {
		s = strings.NewReplacer(" ", "", "\r", "", "\n", "", "\t", "").Replace(s)
	}
	s = strings.TrimRight(s, "=")
	if len(s) > maxEncoded {
		return nil, ErrTooLarge
	}
	if s == "" {
		return nil, errors.New("media: empty content")
	}
	enc := base64.RawStdEncoding
	if strings.ContainsAny(s, "-_") {
		enc = base64.RawURLEncoding
	}
	data, err := enc.DecodeString(s)
	if err != nil {
		return nil, fmt.Errorf("media: invalid base64: %w", err)
	}
	if len(data) > MaxBytes {
		return nil, ErrTooLarge
	}
	if len(data) == 0 {
		return nil, errors.New("media: empty content")
	}
	return data, nil
}

// Detect sniffs the MIME type and maps it to a WhatsApp send kind:
// image, sticker (webp), video, audio, document.
func Detect(data []byte, filename string) (kind, mimeType string) {
	mimeType = http.DetectContentType(data)
	base := strings.TrimSpace(strings.SplitN(mimeType, ";", 2)[0])
	ext := strings.ToLower(filepath.Ext(filename))
	if base == "application/octet-stream" || base == "text/plain" {
		if m := mime.TypeByExtension(ext); m != "" {
			mimeType = m
			base = strings.TrimSpace(strings.SplitN(m, ";", 2)[0])
		}
	}
	if base == "application/ogg" || base == "audio/ogg" || (base == "audio/opus") {
		base, mimeType = "audio/ogg", "audio/ogg"
	}
	if base == "audio/ogg" {
		mimeType = "audio/ogg; codecs=opus"
	}
	switch {
	case base == "image/webp":
		kind = "sticker"
	case strings.HasPrefix(base, "image/"):
		kind = "image"
	case strings.HasPrefix(base, "video/"):
		kind = "video"
	case strings.HasPrefix(base, "audio/"):
		kind = "audio"
	default:
		kind = "document"
	}
	return kind, mimeType
}
