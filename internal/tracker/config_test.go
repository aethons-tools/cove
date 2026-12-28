package tracker

import (
	"strings"
	"testing"
)

func TestGitLabCheck(t *testing.T) {
	states := StateMap{Ready: "status::ready", InProgress: "status::in-progress", InReview: "status::in-review",
		NeedsInput: "status::needs-input", Blocked: "status::blocked"}
	ok := GitLab{Project: "group/name", States: states}
	for _, c := range []struct {
		name string
		edit func(*GitLab)
		want string // "" = valid
	}{
		{"default url", func(*GitLab) {}, ""},
		{"nested groups", func(g *GitLab) { g.Project = "group/sub/deeper/name" }, ""},
		{"https url", func(g *GitLab) { g.URL = "https://gitlab.example.com" }, ""},
		{"http url with port and path", func(g *GitLab) { g.URL = "http://gl.internal:8080/gitlab" }, ""},
		{"done ignored", func(g *GitLab) { g.States.Done = "" }, ""},
		{"other scheme", func(g *GitLab) { g.URL = "ftp://gitlab.com" }, "requisitioner.gitlab.url"},
		{"no scheme", func(g *GitLab) { g.URL = "gitlab.com" }, "requisitioner.gitlab.url"},
		{"no host", func(g *GitLab) { g.URL = "https://" }, "requisitioner.gitlab.url"},
		{"userinfo", func(g *GitLab) { g.URL = "https://oauth2:glpat-secret@gitlab.com" }, "must not carry a user"},
		{"query", func(g *GitLab) { g.URL = "https://gitlab.com/?x=1" }, "must not carry a user"},
		{"fragment", func(g *GitLab) { g.URL = "https://gitlab.com/#x" }, "must not carry a user"},
		{"no project", func(g *GitLab) { g.Project = "" }, "requisitioner.gitlab.project"},
		{"one segment", func(g *GitLab) { g.Project = "name" }, "requisitioner.gitlab.project"},
		{"empty segment", func(g *GitLab) { g.Project = "group//name" }, "requisitioner.gitlab.project"},
		{"dot segment", func(g *GitLab) { g.Project = "group/./name" }, "requisitioner.gitlab.project"},
		{"dot-dot segment", func(g *GitLab) { g.Project = "group/../name" }, "requisitioner.gitlab.project"},
		{"empty ready", func(g *GitLab) { g.States.Ready = " " }, "requisitioner.gitlab.states.ready is required"},
		{"empty in-progress", func(g *GitLab) { g.States.InProgress = "" }, "requisitioner.gitlab.states.in-progress is required"},
		{"empty in-review", func(g *GitLab) { g.States.InReview = "" }, "requisitioner.gitlab.states.in-review is required"},
		{"empty needs-input", func(g *GitLab) { g.States.NeedsInput = "" }, "requisitioner.gitlab.states.needs-input is required"},
		{"empty blocked", func(g *GitLab) { g.States.Blocked = "" }, "requisitioner.gitlab.states.blocked is required"},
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
