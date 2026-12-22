package ext

import (
	"context"
	"testing"

	"github.com/furkanmeclis/pigeonhole/sidecar/internal/store"
)

var _ Settings = (*store.DB)(nil)

type memSettings map[string]string

func (m memSettings) GetSetting(_ context.Context, k string) (string, bool, error) {
	v, ok := m[k]
	return v, ok, nil
}

func (m memSettings) SetSetting(_ context.Context, k, v string) error { m[k] = v; return nil }

func TestExtList_ReflectsEnabled(t *testing.T) {
	ctx := context.Background()
	s := memSettings{}
	l := List(ctx, s)
	if len(l) != 2 || l[0] != (Info{ID: "transcribe", Enabled: false, Version: "1"}) || l[1] != (Info{ID: "redact", Enabled: false, Version: "1"}) {
		t.Fatalf("%+v", l)
	}
	s["ext_transcribe"] = `{"enabled":true}`
	if l = List(ctx, s); !l[0].Enabled {
		t.Fatalf("%+v", l)
	}
	s["ext_transcribe"] = `{"enabled":tru`
	if l = List(ctx, s); l[0].Enabled {
		t.Fatal("corrupt setting must read as off")
	}
}
