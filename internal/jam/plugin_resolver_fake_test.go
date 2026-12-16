package jam

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestFakePluginResolver(t *testing.T) {
	down := errors.New("repository doesn't answer")
	f := &FakePluginResolver{
		Commits: map[string]string{"a@m": "aaaa", "b@m": "bbbb"},
		Errs:    map[string]error{"b@m": down, "c@m": down},
	}
	commits, errs := f.ResolveAll(context.Background())
	if !reflect.DeepEqual(commits, map[string]string{"a@m": "aaaa"}) {
		t.Fatalf("ResolveAll commits = %v", commits)
	}
	if len(errs) != 2 || errs["b@m"] != down || errs["c@m"] != down {
		t.Fatalf("ResolveAll errs = %v", errs)
	}
	commits, errs = f.Resolve(context.Background(), []string{"a@m", "z@m"})
	if !reflect.DeepEqual(commits, map[string]string{"a@m": "aaaa"}) || len(errs) != 1 || errs["z@m"] == nil {
		t.Fatalf("Resolve = %v, %v", commits, errs)
	}
	if got := f.Calls(); !reflect.DeepEqual(got, [][]string{nil, {"a@m", "z@m"}}) {
		t.Fatalf("Calls = %v", got)
	}
}
