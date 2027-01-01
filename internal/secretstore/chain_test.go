package secretstore

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// mapStore is a test Store over a map; err fails every lookup.
type mapStore struct {
	name  string
	vals  map[string]string
	err   error
	asked []string
}

func (m *mapStore) Name() string { return m.name }
func (m *mapStore) Kind() string { return "test" }
func (m *mapStore) Lookup(_ context.Context, name string) (Secret, bool, error) {
	m.asked = append(m.asked, name)
	if m.err != nil {
		return Secret{}, false, m.err
	}
	v, ok := m.vals[name]
	if !ok {
		return Secret{}, false, nil
	}
	return Secret{Value: []byte(v), Version: m.name}, true, nil
}

func TestChainFirstStoreWins(t *testing.T) {
	managed := &mapStore{name: "managed", vals: map[string]string{"pat": "m-pat"}}
	local := &mapStore{name: "local", vals: map[string]string{"pat": "l-pat", "db": "l-db"}}
	c := Chain{managed, local}

	s, from, ok, err := c.Lookup(context.Background(), "pat")
	if err != nil || !ok || string(s.Value) != "m-pat" || from != managed {
		t.Fatalf("pat = %q from %v, %v, %v", s.Value, from, ok, err)
	}
	if len(local.asked) != 0 {
		t.Fatalf("local asked %v after managed supplied", local.asked)
	}

	s, from, ok, err = c.Lookup(context.Background(), "db")
	if err != nil || !ok || string(s.Value) != "l-db" || from != local {
		t.Fatalf("db = %q from %v, %v, %v", s.Value, from, ok, err)
	}
}

func TestChainNoStoreHasIt(t *testing.T) {
	a := &mapStore{name: "a"}
	b := &mapStore{name: "b"}
	s, from, ok, err := Chain{a, b}.Lookup(context.Background(), "x")
	if err != nil || ok || from != nil || s.Value != nil {
		t.Fatalf("got %q from %v, %v, %v; want not found", s.Value, from, ok, err)
	}
	if len(a.asked) != 1 || len(b.asked) != 1 {
		t.Fatalf("asked a %v, b %v; want both once", a.asked, b.asked)
	}
}

func TestChainStoreErrorStops(t *testing.T) {
	boom := errors.New("permission denied")
	managed := &mapStore{name: "managed", err: boom}
	local := &mapStore{name: "local", vals: map[string]string{"pat": "l-pat"}}

	s, from, ok, err := Chain{managed, local}.Lookup(context.Background(), "pat")
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if ok || s.Value != nil || from != managed {
		t.Fatalf("got %q from %v, ok %v; want nothing, from managed", s.Value, from, ok)
	}
	if len(local.asked) != 0 {
		t.Fatalf("local asked %v after managed failed", local.asked)
	}
	var se *StoreError
	if !errors.As(err, &se) || se.Store != "managed" || se.Credential != "pat" {
		t.Fatalf("err = %#v, want a *StoreError naming managed and pat", err)
	}
	for _, want := range []string{`"managed"`, `"pat"`} {
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("err %q doesn't name %s", err, want)
		}
	}
}

func TestChainNames(t *testing.T) {
	got := Chain{&mapStore{name: "a"}, &mapStore{name: "b"}}.Names()
	if strings.Join(got, ",") != "a,b" {
		t.Fatalf("Names = %v", got)
	}
}
