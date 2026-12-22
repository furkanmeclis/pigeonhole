package wa

import (
	"fmt"
	"regexp"

	waLog "go.mau.fi/whatsmeow/util/log"
)

// whatsmeow logs JIDs of every chat (allowed or not) before the gate sees the event, so all
// of its output is redacted and Debug is always suppressed.
var redactPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\d{5,}(\.\d+)?(:\d+)?@(s\.whatsapp\.net|lid)`),
	regexp.MustCompile(`[\d-]{10,}@g\.us`),
	regexp.MustCompile(`\+?\d{8,}`),
}

func redact(s string) string {
	for _, re := range redactPatterns {
		s = re.ReplaceAllString(s, "***")
	}
	return s
}

type redactingLogger struct{ inner waLog.Logger }

// redactLogger wraps inner: messages are formatted, phone numbers / LIDs / group ids are
// replaced with ***, and Debug output is dropped regardless of the app's log level.
func redactLogger(inner waLog.Logger) waLog.Logger { return redactingLogger{inner} }

func (r redactingLogger) Errorf(msg string, args ...any) {
	r.inner.Errorf("%s", redact(fmt.Sprintf(msg, args...)))
}
func (r redactingLogger) Warnf(msg string, args ...any) {
	r.inner.Warnf("%s", redact(fmt.Sprintf(msg, args...)))
}
func (r redactingLogger) Infof(msg string, args ...any) {
	r.inner.Infof("%s", redact(fmt.Sprintf(msg, args...)))
}
func (r redactingLogger) Debugf(string, ...any) {}
func (r redactingLogger) Sub(module string) waLog.Logger {
	return redactingLogger{r.inner.Sub(module)}
}
