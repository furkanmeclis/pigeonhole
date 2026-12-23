// Command pigeonhole-demo-seed fills an empty Pigeonhole home with fake data for screenshots and UI
// work: three projects, contacts with +90 555 000 00 1x numbers, one fake group, two agents,
// about forty activity entries and a few messages. Nothing here is a real person or chat.
//
// It is a developer tool: not bundled with the app and not built by scripts/build-sidecar.sh.
//
//	PIGEONHOLE_HOME=$(mktemp -d) go run ./cmd/pigeonhole-demo-seed
//	go run ./cmd/pigeonhole-demo-seed /path/to/empty/home
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/app"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/control"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/model"
	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "pigeonhole-demo-seed:", err)
		os.Exit(1)
	}
}

func run() error {
	home := os.Getenv("PIGEONHOLE_HOME")
	if len(os.Args) > 1 {
		home = os.Args[1]
	}
	if home == "" {
		return errors.New("set PIGEONHOLE_HOME or pass the home directory as the only argument")
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	dbPath := filepath.Join(home, "app.db")
	if _, err := os.Stat(dbPath); err == nil {
		return fmt.Errorf("%s already exists: seed only an empty home", dbPath)
	}
	ctx := context.Background()
	db, err := store.Open(ctx, dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := Seed(ctx, db, time.Now()); err != nil {
		return err
	}
	fmt.Println("seeded", home)
	return nil
}

type contact struct{ pn, name string }

// Seed writes the demo data set relative to now.
func Seed(ctx context.Context, db *store.DB, now time.Time) error {
	at := func(minAgo int) time.Time { return now.Add(-time.Duration(minAgo) * time.Minute) }
	jid := func(pn string) string { return pn[1:] + "@s.whatsapp.net" }

	type proj struct {
		name, notes string
		contacts    []contact
		group       *contact
	}
	projects := []proj{
		{"Acme Bakery", "Wholesale orders and delivery slots", []contact{
			{"+905550000010", "Ayşe Demir"}, {"+905550000011", "Mert Kaya"}, {"+905550000012", "Bakery front desk"},
		}, nil},
		{"Northwind Logistics", "Shipment tracking for the Q1 contract", []contact{
			{"+905550000013", "Elif Şahin"}, {"+905550000014", "Can Yıldız"},
		}, &contact{"120363000000000001@g.us", "Northwind Ops"}},
		{"Personal", "", []contact{
			{"+905550000015", "Deniz"}, {"+905550000010", "Ayşe Demir"},
		}, nil},
	}

	var ids []string
	audit := func(minAgo int, actor, action, target, result, detail string) error {
		return db.Audit(ctx, store.Entry{TS: at(minAgo), Actor: actor, Action: action, Target: target, Result: result, Detail: detail})
	}
	you := control.UserActor
	if err := audit(300, you, "risk_ack", "", "ok", at(300).UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if err := db.SetSetting(ctx, "risk_ack", at(300).UTC().Format(time.RFC3339)); err != nil {
		return err
	}
	if err := audit(298, you, "connect", "", "ok", ""); err != nil {
		return err
	}
	for i, p := range projects {
		pr, err := db.CreateProject(ctx, p.name, "")
		if err != nil {
			return err
		}
		if p.notes != "" {
			if err := db.SetProjectNotes(ctx, pr.ID, p.notes); err != nil {
				return err
			}
		}
		ids = append(ids, pr.ID)
		if err := audit(295-i*5, you, "project.create", pr.ID, "ok", p.name); err != nil {
			return err
		}
		for _, c := range p.contacts {
			m := store.Member{Kind: "contact", JID: jid(c.pn), PN: c.pn, DisplayName: c.name, AddedAt: at(290 - i*5)}
			if err := db.AddMember(ctx, pr.ID, m); err != nil {
				return err
			}
			if err := audit(290-i*5, you, "member.add", m.JID, "ok", pr.ID); err != nil {
				return err
			}
		}
		if g := p.group; g != nil {
			m := store.Member{Kind: "group", JID: g.pn, DisplayName: g.name, AddedAt: at(288 - i*5)}
			if err := db.AddMember(ctx, pr.ID, m); err != nil {
				return err
			}
			if err := audit(288-i*5, you, "member.add", m.JID, "ok", pr.ID); err != nil {
				return err
			}
		}
	}

	cc, _, err := db.CreateAgent(ctx, "claude-code", true, []string{ids[0], ids[1]})
	if err != nil {
		return err
	}
	cx, _, err := db.CreateAgent(ctx, "codex", false, []string{ids[1]})
	if err != nil {
		return err
	}
	for i, a := range []store.Agent{cc, cx} {
		if err := audit(270-i, you, "agent.create", a.ID, "ok", a.Name); err != nil {
			return err
		}
	}
	if err := audit(265, you, "settings.update", "", "ok", "limits_chat_per_hour=20"); err != nil {
		return err
	}

	ayse, mert, elif := jid("+905550000010"), jid("+905550000011"), jid("+905550000013")
	ops := "120363000000000001@g.us"
	rows := []struct {
		min                                   int
		actor, action, target, result, detail string
	}{
		{240, "claude-code", "hello", "", "ok", "client=claude-code 2.1; purpose=Draft replies to bakery wholesale orders"},
		{239, "claude-code", "list_projects", "", "ok", "2 projects"},
		{238, "claude-code", "get_history", ayse, "ok", "20 messages"},
		{236, "claude-code", "open_monitor", ids[0], "ok", ""},
		{230, "claude-code", "wait_for_messages", ids[0], "ok", "1 event"},
		{229, "claude-code", "send_attempt", ayse, "attempt", "tool=send_message"},
		{229, "claude-code", "send_message", ayse, "ok", "42 chars"},
		{200, "codex", "hello", "", "ok", "client=codex 0.9; purpose=Summarise shipment updates"},
		{199, "codex", "list_projects", "", "ok", "1 project"},
		{198, "codex", "get_history", ops, "ok", "50 messages"},
		{197, "codex", "get_history", elif, "ok", "12 messages"},
		{195, "codex", "send_attempt", ops, "denied", "agent is read-only"},
		{180, "claude-code", "wait_for_messages", ids[0], "ok", "2 events"},
		{179, "claude-code", "get_media", mert, "ok", "image/jpeg 182 KB"},
		{178, "claude-code", "mark_read", mert, "ok", ""},
		{176, "claude-code", "send_attempt", mert, "attempt", "tool=send_reaction"},
		{176, "claude-code", "send_reaction", mert, "ok", "👍"},
		{150, "anonymous", "auth", "", "denied", "unknown token"},
		{120, "claude-code", "send_attempt", ayse, "attempt", "tool=send_media"},
		{120, "claude-code", "send_media", ayse, "error", "upload failed: connection reset"},
		{118, "claude-code", "send_attempt", ayse, "attempt", "tool=send_media"},
		{118, "claude-code", "send_media", ayse, "ok", "document 64 KB"},
		{90, you, "kill_switch", "", "ok", "on"},
		{86, "claude-code", "send_attempt", elif, "denied", "kill switch on"},
		{80, you, "kill_switch", "", "ok", "off"},
		{45, "claude-code", "send_attempt", elif, "attempt", "tool=send_message"},
		{45, "claude-code", "send_message", elif, "ok", "88 chars"},
		{30, "codex", "wait_for_messages", ids[1], "ok", "timeout"},
		{12, "claude-code", "close_monitor", ids[0], "ok", ""},
		{5, "claude-code", "open_monitor", ids[1], "ok", ""},
	}
	for _, r := range rows {
		if err := audit(r.min, r.actor, r.action, r.target, r.result, r.detail); err != nil {
			return err
		}
	}

	msgs := []model.Event{
		{ID: "DEMO01", Chat: ayse, Sender: ayse, SenderName: "Ayşe Demir", TS: at(231), Type: "text", Text: "Can we move Friday's delivery to 7am?"},
		{ID: "DEMO02", Chat: ayse, Sender: "905550000000@s.whatsapp.net", FromMe: true, TS: at(229), Type: "text", Text: "Yes, 7am Friday works. See you then."},
		{ID: "DEMO03", Chat: mert, Sender: mert, SenderName: "Mert Kaya", TS: at(181), Type: "text", Text: "New price list attached."},
		{ID: "DEMO04", Chat: ops, ChatName: "Northwind Ops", Sender: elif, SenderName: "Elif Şahin", TS: at(60), Type: "text", Text: "Truck 12 left the depot."},
		{ID: "DEMO05", Chat: elif, Sender: elif, SenderName: "Elif Şahin", TS: at(50), Type: "text", Text: "ETA for the Izmir shipment?"},
	}
	for _, m := range msgs {
		if err := db.SaveMessage(ctx, m); err != nil {
			return err
		}
	}

	// 37 sends spread over the last 20 hours fill the account/day window the menu-bar panel
	// shows. (The per-agent and per-chat windows are in memory only and start empty.)
	var sent []time.Time
	for i := 37; i > 0; i-- {
		sent = append(sent, at(i*32).UTC())
	}
	b, err := json.Marshal(sent)
	if err != nil {
		return err
	}
	return db.SetSetting(ctx, app.LimiterKey, string(b))
}
