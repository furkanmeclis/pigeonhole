package gate

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

func TestGate_WithRealStore(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "Pigeonhole")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(ctx, filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	p, err := db.CreateProject(ctx, "P", "#fff")
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddMember(ctx, p.ID, store.Member{Kind: "contact", JID: pnA, PN: pnA}); err != nil {
		t.Fatal(err)
	}
	if err := db.PutLIDMapping(ctx, lidA, pnA); err != nil {
		t.Fatal(err)
	}

	g := New(db.MembershipIndex, StoreResolver(db.PNForLID))
	if err := g.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := g.Projects(ctx, jid(t, lidA)); !reflect.DeepEqual(got, []string{p.ID}) {
		t.Fatalf("Projects(lidA) = %v", got)
	}
	if _, ok := g.Canonical(ctx, jid(t, lidB)); ok {
		t.Fatal("unknown LID resolved via store")
	}

	if err := db.ArchiveProject(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if err := g.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if got := g.Projects(ctx, jid(t, pnA)); len(got) != 0 {
		t.Fatalf("archived project still allows chat: %v", got)
	}
	if g.CanSend([]string{p.ID}, jid(t, pnA)) {
		t.Fatal("CanSend into archived project = true")
	}
}
