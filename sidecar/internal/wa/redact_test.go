package wa

import (
	"fmt"
	"strings"
	"testing"

	waLog "go.mau.fi/whatsmeow/util/log"
)

type capLog struct{ lines *[]string }

func (c capLog) out(level, msg string, args ...any) {
	*c.lines = append(*c.lines, level+" "+fmt.Sprintf(msg, args...))
}
func (c capLog) Warnf(m string, a ...any)  { c.out("WARN", m, a...) }
func (c capLog) Errorf(m string, a ...any) { c.out("ERROR", m, a...) }
func (c capLog) Infof(m string, a ...any)  { c.out("INFO", m, a...) }
func (c capLog) Debugf(m string, a ...any) { c.out("DEBUG", m, a...) }
func (c capLog) Sub(string) waLog.Logger   { return c }

func TestRedactLogger(t *testing.T) {
	var lines []string
	l := redactLogger(capLog{&lines})
	l.Errorf("Error decrypting message %s from %s", "3EB0ABCDEF", "905551112233:12@s.whatsapp.net")
	l.Warnf("lid %s pn %s", "123456789012345@lid", "905551112233@s.whatsapp.net")
	l.Infof("group %s", "120363025246125486@g.us")
	l.Infof("old group %s", "905551112233-1600000000@g.us")
	l.Warnf("number %s and %s", "+905551112233", "905551112233")
	l.Sub("sub").Errorf("in sub %s", "905551112233@s.whatsapp.net")
	l.Infof("Successfully authenticated")
	l.Debugf("debug %s", "anything")
	l.Sub("x").Debugf("debug sub")

	want := []string{
		"ERROR Error decrypting message 3EB0ABCDEF from ***",
		"WARN lid *** pn ***",
		"INFO group ***",
		"INFO old group ***",
		"WARN number *** and ***",
		"ERROR in sub ***",
		"INFO Successfully authenticated",
	}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(lines, "\n"), strings.Join(want, "\n"))
	}
}
