package wa

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
)

// Username lookup errors.
var (
	ErrBadUsername      = errors.New("wa: invalid username")
	ErrUsernameNotFound = errors.New("wa: username not found")
	// ErrUsernameKey: the account has a username key and it was missing or wrong. WhatsApp does
	// not say which.
	ErrUsernameKey = errors.New("wa: username key missing or wrong")
)

var (
	usernameRe    = regexp.MustCompile(`^[A-Za-z0-9_.]{3,35}$`)
	usernameKeyRe = regexp.MustCompile(`^([0-9]{4}|[A-Z0-9]{6})$`)
)

// cleanUsername strips spaces, invisible formatting characters and a leading "@". A username has
// at least one letter, so a phone number is never one.
func cleanUsername(s string) (string, error) {
	s = strings.TrimPrefix(stripInvisible(s), "@")
	if !usernameRe.MatchString(s) || !strings.ContainsFunc(s, unicode.IsLetter) {
		return "", ErrBadUsername
	}
	return s, nil
}

func stripInvisible(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) {
			return -1
		}
		return r
	}, s))
}

// CheckUsername looks up a WhatsApp username and returns the account's JID and the username.
// key is the username key the account may ask for ("" if none). The JID is the phone-number JID
// if the number is known, otherwise the LID: people can hide their number.
//
// whatsmeow has no call for this, so the usync query WhatsApp Web uses is sent directly.
func (c *Client) CheckUsername(ctx context.Context, username, key string) (types.JID, string, error) {
	name, err := cleanUsername(username)
	if err != nil {
		return types.JID{}, "", err
	}
	key = strings.ToUpper(stripInvisible(key))
	if key != "" && !usernameKeyRe.MatchString(key) {
		return types.JID{}, "", ErrUsernameKey
	}
	cli := c.current()
	if cli == nil {
		return types.JID{}, "", ErrNotConnected
	}
	in := cli.DangerousInternals()
	resp, err := in.SendIQ(ctx, whatsmeow.DangerousInfoQuery{
		Namespace: "usync",
		Type:      "get",
		To:        types.ServerJID,
		Content:   []waBinary.Node{usernameQuery(in.GenerateRequestID(), name, key)},
	})
	if err != nil {
		return types.JID{}, "", err
	}
	lid, pn, err := parseUsernameResult(resp)
	if err != nil {
		return types.JID{}, "", err
	}
	if lid.IsEmpty() {
		return pn, name, nil
	}
	if !pn.IsEmpty() {
		if err := c.db.PutLIDMapping(ctx, lid.String(), pn.String()); err != nil {
			c.log.Warn().Err(err).Msg("lid_map write failed")
		}
		return pn, name, nil
	}
	if known, err := c.Resolver().PNForLID(ctx, lid); err == nil {
		return known, name, nil
	}
	return lid, name, nil
}

func usernameQuery(sid, username, key string) waBinary.Node {
	attrs := waBinary.Attrs{"username": username}
	if key != "" {
		attrs["pin"] = key
	}
	return waBinary.Node{
		Tag:   "usync",
		Attrs: waBinary.Attrs{"sid": sid, "mode": "query", "last": "true", "index": "0", "context": "interactive"},
		Content: []waBinary.Node{
			{Tag: "query", Content: []waBinary.Node{{Tag: "contact", Attrs: waBinary.Attrs{"addressing_mode": "lid"}}}},
			{Tag: "list", Content: []waBinary.Node{{Tag: "user", Content: []waBinary.Node{{Tag: "contact", Attrs: attrs}}}}},
		},
	}
}

// parseUsernameResult reads the answer to usernameQuery. At least one of lid and pn is set when
// err is nil. Anything unexpected is an error: a wrong account must never be returned.
func parseUsernameResult(resp *waBinary.Node) (lid, pn types.JID, err error) {
	list, ok := resp.GetOptionalChildByTag("usync", "list")
	if !ok {
		return lid, pn, errors.New("wa: unexpected answer to the username lookup")
	}
	users := list.GetChildrenByTag("user")
	if len(users) == 0 {
		return lid, pn, ErrUsernameNotFound
	}
	contact, ok := users[0].GetOptionalChildByTag("contact")
	if len(users) != 1 || !ok {
		return lid, pn, errors.New("wa: unexpected answer to the username lookup")
	}
	if e, bad := contact.GetOptionalChildByTag("error"); bad {
		return lid, pn, fmt.Errorf("wa: username lookup refused (code %s)", e.AttrGetter().OptionalString("code"))
	}
	if contact.AttrGetter().OptionalString("type") == "out" {
		return lid, pn, ErrUsernameNotFound
	}
	ag := users[0].AttrGetter()
	for _, a := range []string{"jid", "pn_jid"} {
		switch j := ag.OptionalJIDOrEmpty(a).ToNonAD(); {
		case j.User == "":
		case j.Server == types.HiddenUserServer:
			lid = j
		case j.Server == types.DefaultUserServer:
			pn = j
		}
	}
	if lid.IsEmpty() && pn.IsEmpty() {
		// WhatsApp leaves the JID out when the username key is missing or wrong.
		return lid, pn, ErrUsernameKey
	}
	return lid, pn, nil
}
