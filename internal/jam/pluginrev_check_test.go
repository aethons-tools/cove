package jam

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestStorePluginResolutionsKeepsLastOnFailure(t *testing.T) {
	st := NewMemStore()
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	if err := st.PutPluginRev(PluginRev{Plugin: "protophor@aethons-tools", Commit: commitBefore, ResolvedAt: t0}); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	t1 := t0.Add(time.Hour)
	StorePluginResolutions(st, log, t1,
		map[string]string{"a@m": commitAfter},
		map[string]error{"protophor@aethons-tools": errors.New("repository doesn't answer")})

	if c, _ := st.PluginRev("protophor@aethons-tools"); c != commitBefore {
		t.Fatalf("failed plugin = %q; want its last resolution kept", c)
	}
	if got := st.PluginRevs(); len(got) != 2 || got[0] != (PluginRev{Plugin: "a@m", Commit: commitAfter, ResolvedAt: t1}) {
		t.Fatalf("PluginRevs = %v", got)
	}
	out := logs.String()
	if !strings.Contains(out, "level=WARN") || !strings.Contains(out, "plugin=protophor@aethons-tools") || !strings.Contains(out, "kept="+commitBefore) {
		t.Fatalf("log = %q; want a warning naming the plugin", out)
	}
}

func TestRunPluginChecksInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		st := NewMemStore()
		r := &FakePluginResolver{Commits: map[string]string{"a@m": commitAfter}}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() {
			RunPluginChecks(ctx, r, st, 15*time.Minute, slog.New(slog.DiscardHandler))
			close(done)
		}()
		synctest.Wait()
		if n := len(r.Calls()); n != 1 {
			t.Fatalf("calls at startup = %d; want 1", n)
		}
		if c, ok := st.PluginRev("a@m"); !ok || c != commitAfter {
			t.Fatalf("stored = %q, %v", c, ok)
		}
		time.Sleep(15*time.Minute - time.Second)
		synctest.Wait()
		if n := len(r.Calls()); n != 1 {
			t.Fatalf("calls before the interval = %d; want 1", n)
		}
		time.Sleep(time.Second)
		synctest.Wait()
		if n := len(r.Calls()); n != 2 {
			t.Fatalf("calls after one interval = %d; want 2", n)
		}
		time.Sleep(30 * time.Minute)
		synctest.Wait()
		if n := len(r.Calls()); n != 4 {
			t.Fatalf("calls after three intervals = %d; want 4", n)
		}
		cancel()
		<-done
	})
}

// stoppingResolver stops the checks while it resolves, as serve's shutdown
// would, and reports a failure.
type stoppingResolver struct{ stop context.CancelFunc }

func (r stoppingResolver) ResolveAll(ctx context.Context) (map[string]string, map[string]error) {
	r.stop()
	return map[string]string{"a@m": commitAfter}, map[string]error{"b@m": ctx.Err()}
}

func (r stoppingResolver) Resolve(ctx context.Context, _ []string) (map[string]string, map[string]error) {
	return r.ResolveAll(ctx)
}

func TestRunPluginChecksStoresNothingOnceStopped(t *testing.T) {
	st := NewMemStore()
	var logs bytes.Buffer
	ctx, cancel := context.WithCancel(context.Background())
	RunPluginChecks(ctx, stoppingResolver{cancel}, st, time.Minute, slog.New(slog.NewTextHandler(&logs, nil)))
	if got := st.PluginRevs(); len(got) != 0 || logs.Len() != 0 {
		t.Fatalf("after a stop mid-check: stored %v, logged %q; want neither", got, logs.String())
	}
}
