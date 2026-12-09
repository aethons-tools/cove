package kit

import (
	"strings"
	"testing"
)

func TestGitLabTrackerCheck(t *testing.T) {
	states := StateMap{Ready: "status::ready", InProgress: "status::in-progress", InReview: "status::in-review",
		NeedsInput: "status::needs-input", Blocked: "status::blocked"}
	ok := GitLabTracker{Project: "group/name", States: states}
	for _, c := range []struct {
		name string
		edit func(*GitLabTracker)
		want string // "" = valid
	}{
		{"default url", func(*GitLabTracker) {}, ""},
		{"nested groups", func(g *GitLabTracker) { g.Project = "group/sub/deeper/name" }, ""},
		{"https url", func(g *GitLabTracker) { g.URL = "https://gitlab.example.com" }, ""},
		{"http url with port and path", func(g *GitLabTracker) { g.URL = "http://gl.internal:8080/gitlab" }, ""},
		{"done ignored", func(g *GitLabTracker) { g.States.Done = "" }, ""},
		{"other scheme", func(g *GitLabTracker) { g.URL = "ftp://gitlab.com" }, "requisitioner.gitlab.url"},
		{"no scheme", func(g *GitLabTracker) { g.URL = "gitlab.com" }, "requisitioner.gitlab.url"},
		{"no host", func(g *GitLabTracker) { g.URL = "https://" }, "requisitioner.gitlab.url"},
		{"userinfo", func(g *GitLabTracker) { g.URL = "https://oauth2:glpat-secret@gitlab.com" }, "must not carry a user"},
		{"query", func(g *GitLabTracker) { g.URL = "https://gitlab.com/?x=1" }, "must not carry a user"},
		{"fragment", func(g *GitLabTracker) { g.URL = "https://gitlab.com/#x" }, "must not carry a user"},
		{"no project", func(g *GitLabTracker) { g.Project = "" }, "requisitioner.gitlab.project"},
		{"one segment", func(g *GitLabTracker) { g.Project = "name" }, "requisitioner.gitlab.project"},
		{"empty segment", func(g *GitLabTracker) { g.Project = "group//name" }, "requisitioner.gitlab.project"},
		{"dot segment", func(g *GitLabTracker) { g.Project = "group/./name" }, "requisitioner.gitlab.project"},
		{"dot-dot segment", func(g *GitLabTracker) { g.Project = "group/../name" }, "requisitioner.gitlab.project"},
		{"empty ready", func(g *GitLabTracker) { g.States.Ready = " " }, "requisitioner.gitlab.states.ready is required"},
		{"empty in-progress", func(g *GitLabTracker) { g.States.InProgress = "" }, "requisitioner.gitlab.states.in-progress is required"},
		{"empty in-review", func(g *GitLabTracker) { g.States.InReview = "" }, "requisitioner.gitlab.states.in-review is required"},
		{"empty needs-input", func(g *GitLabTracker) { g.States.NeedsInput = "" }, "requisitioner.gitlab.states.needs-input is required"},
		{"empty blocked", func(g *GitLabTracker) { g.States.Blocked = "" }, "requisitioner.gitlab.states.blocked is required"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := ok
			c.edit(&g)
			err := g.Check("requisitioner.gitlab")
			if c.want == "" {
				if err != nil {
					t.Fatalf("Check = %v; want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("Check = %v; want an error containing %q", err, c.want)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatalf("Check = %v; echoes the url's secret", err)
			}
		})
	}
}

func TestGitLabTrackerURLDefault(t *testing.T) {
	for _, c := range []struct{ url, base, host string }{
		{"", "https://gitlab.com", "gitlab.com"},
		{"https://GitLab.Example.com", "https://GitLab.Example.com", "gitlab.example.com"},
		{"http://gl.internal:8080/gitlab", "http://gl.internal:8080/gitlab", "gl.internal:8080"},
		{"https://gitlab.com:443", "https://gitlab.com:443", "gitlab.com"},
		{"http://gl.internal:80", "http://gl.internal:80", "gl.internal"},
		{"http://gl.internal:443", "http://gl.internal:443", "gl.internal:443"},
		{"https://[::1]:8443", "https://[::1]:8443", "[::1]:8443"},
		{"https://[::1]:443", "https://[::1]:443", "[::1]"},
		{"https://[FE80::1]", "https://[FE80::1]", "[fe80::1]"},
	} {
		g := GitLabTracker{URL: c.url}
		if got := g.BaseURL(); got != c.base {
			t.Errorf("BaseURL(%q) = %q; want %q", c.url, got, c.base)
		}
		if got := g.Host(); got != c.host {
			t.Errorf("Host(%q) = %q; want %q", c.url, got, c.host)
		}
	}
}
