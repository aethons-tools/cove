package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
)

// shortIDJam is a fake Jam that knows a few things by their full and short
// ids, logs each request ("METHOD /path"), and 404s anything else, so a
// command that skips resolving a short id fails.
type shortIDJam struct {
	*httptest.Server
	mu       sync.Mutex
	reqs     []string
	noShort  bool // POST /admin/ids/short 404s, as on a Jam before short ids
	upgrades []string
}

var shortIDs = map[ident.ID]string{
	"ses_full42": "ses_aa0042",
	"acc_full7":  "acc_aa0007",
	"rom_full1":  "rom_aa0001",
}

func newShortIDJam(t *testing.T) *shortIDJam {
	t.Helper()
	f := &shortIDJam{}
	f.Server = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.Close)
	return f
}

func (f *shortIDJam) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reqs = append(f.reqs, r.Method+" "+r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	reply := func(v any) { _ = json.NewEncoder(w).Encode(v) }
	acc := jam.AccountView{Account: jam.Account{ID: "acc_full7", ConnectionID: "con_full1", ServiceUID: "123"}, Connection: "discord"}
	switch p := r.Method + " " + r.URL.Path; {
	case strings.HasPrefix(p, "GET /admin/ids/"):
		s := strings.TrimPrefix(r.URL.Path, "/admin/ids/")
		for full, short := range shortIDs {
			if s == short || s == string(full) {
				reply(jam.IDView{ID: full, ShortID: short})
				return
			}
		}
		http.NotFound(w, r)
	case p == "POST /admin/ids/short":
		if f.noShort {
			http.NotFound(w, r)
			return
		}
		var b jam.ShortIDsBody
		_ = json.NewDecoder(r.Body).Decode(&b)
		out := jam.ShortIDsResult{ShortIDs: map[ident.ID]string{}}
		for _, id := range b.IDs {
			if s, ok := shortIDs[id]; ok {
				out.ShortIDs[id] = s
			}
		}
		reply(out)
	case p == "GET /admin/coves":
		upgrade := ""
		if len(f.upgrades) > 0 {
			upgrade, f.upgrades = f.upgrades[0], f.upgrades[1:]
		}
		reply([]jam.CoveSummary{{ID: "ses_full42", Name: "w1", Role: "guest", Phase: "live", Image: "ok", Upgrade: upgrade}})
	case p == "POST /admin/coves/ses_full42/upgrade":
		reply(jam.UpgradeResult{Pending: true, State: "queued"})
	case p == "DELETE /admin/coves/ses_full42":
		w.WriteHeader(http.StatusNoContent)
	case p == "GET /admin/instances/ses_full42/setup":
		reply(jam.StudioSetup{Subject: "ses_full42"})
	case p == "GET /admin/users/alice":
		reply(jam.UserView{User: jam.User{ID: "usr_full1", Name: "alice"}, Accounts: []jam.AccountView{acc}})
	case p == "POST /admin/accounts":
		w.WriteHeader(http.StatusCreated)
		reply(acc)
	case p == "GET /admin/projects/acme/rooms":
		reply([]jam.RoomView{{ID: "rom_full1", Name: "general", Connection: "discord", Ref: "c1"}})
	case p == "GET /admin/connections":
		reply([]jam.Connection{{ID: "con_full1", Kind: "discord", Name: "discord"}})
	default:
		http.NotFound(w, r)
	}
}

// requests returns the requests so far and clears the log.
func (f *shortIDJam) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.reqs
	f.reqs = nil
	return r
}

// TestShortIDResolution: each command that names a thing by its short id
// resolves it before acting, and each table shows short ids (full ids under
// --full-ids, or from a Jam without short ids).
func TestShortIDResolution(t *testing.T) {
	defer func(d time.Duration) { standingWaitPoll = d }(standingWaitPoll)
	standingWaitPoll = time.Millisecond
	f := newShortIDJam(t)
	exec := func(want int, argv ...string) (string, string) {
		t.Helper()
		var out, errb bytes.Buffer
		if code := run(append(argv, "--admin-url", f.URL), func(string) string { return "" }, &out, &errb); code != want {
			t.Fatalf("%v: exit=%d, want %d; stdout=%q stderr=%q", argv, code, want, out.String(), errb.String())
		}
		return out.String(), errb.String()
	}
	contains := func(name, got, want string) {
		t.Helper()
		if !strings.Contains(got, want) {
			t.Errorf("%s = %q, want it to contain %q", name, got, want)
		}
	}

	t.Run("studio inspect", func(t *testing.T) {
		f.requests()
		exec(0, "studio", "inspect", "ses_aa0042")
		contains("requests", strings.Join(f.requests(), ","), "GET /admin/instances/ses_full42/setup")
	})
	t.Run("teardown", func(t *testing.T) {
		out, _ := exec(0, "studio", "teardown", "ses_aa0042")
		if out != "tore down ses_aa0042\n" {
			t.Errorf("teardown = %q", out)
		}
		contains("requests", strings.Join(f.requests(), ","), "DELETE /admin/coves/ses_full42")
	})
	t.Run("teardown dry run", func(t *testing.T) {
		out, _ := exec(0, "--dry-run", "studio", "teardown", "ses_aa0042")
		if out != "would tear down ses_full42 (name=w1 role=guest phase=live)\n" {
			t.Errorf("teardown --dry-run = %q", out)
		}
		if reqs := strings.Join(f.requests(), ","); strings.Contains(reqs, "DELETE") {
			t.Errorf("teardown --dry-run requests = %s, want no DELETE", reqs)
		}
	})
	t.Run("upgrade", func(t *testing.T) {
		out, _ := exec(0, "studio", "upgrade", "--id", "ses_aa0042")
		contains("upgrade", out, "upgrade of studio ses_aa0042 queued")
	})
	t.Run("upgrade wait", func(t *testing.T) {
		f.upgrades = []string{"preparing"}
		out, _ := exec(0, "studio", "upgrade", "--id", "ses_aa0042", "--wait")
		if want := "upgrade of ses_aa0042: preparing\nupgraded studio ses_aa0042: phase=live image=ok (conversation and workspace kept)\n"; out != want {
			t.Errorf("upgrade --wait = %q, want %q", out, want)
		}
	})
	t.Run("status bad usage", func(t *testing.T) {
		f.requests()
		exec(2, "studio", "status", "--id", "ses_aa0042")
		if reqs := f.requests(); len(reqs) != 0 {
			t.Errorf("status without --activity called Jam: %v", reqs)
		}
	})
	t.Run("room list", func(t *testing.T) {
		out, _ := exec(0, "room", "list", "acme")
		if out != "room\tgeneral\trom_aa0001\tdiscord\tref=c1\n" {
			t.Errorf("room list = %q", out)
		}
	})
	t.Run("user show", func(t *testing.T) {
		out, _ := exec(0, "user", "show", "alice")
		contains("user show", out, "account\tacc_aa0007\tdiscord")
	})
	t.Run("account add", func(t *testing.T) {
		out, errb := exec(0, "account", "add", "--connection", "discord", "--uid", "123")
		contains("account add", out, "account\tacc_aa0007\tdiscord")
		if errb != "" {
			t.Errorf("account add stderr = %q, want none", errb)
		}
	})
	t.Run("connection list full ids", func(t *testing.T) {
		out, _ := exec(0, "--full-ids", "connection", "list")
		contains("connection list --full-ids", out, "connection\tdiscord\tcon_full1\t")
	})
	t.Run("Jam without short ids", func(t *testing.T) {
		f.noShort = true
		defer func() { f.noShort = false }()
		out, _ := exec(0, "studio", "list")
		if !strings.HasPrefix(out, "ses_full42\tname=w1\t") {
			t.Errorf("studio list on a Jam without short ids = %q, want the full id", out)
		}
	})
}
