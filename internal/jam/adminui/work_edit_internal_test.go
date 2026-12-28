package adminui

import (
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
)

// A cutover's block names no tracker, and its PR watcher reads what it
// read before: a GitHub or GitLab tracker's connection (and GitLab's url)
// when the block named no pull-requests connection of its own.
func TestWithoutTracker(t *testing.T) {
	for name, tc := range map[string]struct {
		in   jam.ProjectRequisitioner
		want jam.ProjectRequisitioner
	}{
		"linear": {jam.ProjectRequisitioner{Role: "w", Connection: "con_lin", PullRequests: "con_gh", Linear: &kit.LinearTracker{Team: "COV"}},
			jam.ProjectRequisitioner{Role: "w", PullRequests: "con_gh"}},
		"github": {jam.ProjectRequisitioner{Role: "w", Connection: "con_gh", GitHub: &kit.GitHubTracker{Repo: "acme/web"}},
			jam.ProjectRequisitioner{Role: "w", PullRequests: "con_gh"}},
		"github with its own pull-requests": {jam.ProjectRequisitioner{Role: "w", Connection: "con_gh", PullRequests: "con_gh2", GitHub: &kit.GitHubTracker{Repo: "acme/web"}},
			jam.ProjectRequisitioner{Role: "w", PullRequests: "con_gh2"}},
		"gitlab": {jam.ProjectRequisitioner{Role: "w", Connection: "con_gl", GitLab: &kit.GitLabTracker{URL: " https://gl.example.com ", Project: "acme/web"}},
			jam.ProjectRequisitioner{Role: "w", PullRequests: "con_gl", GitLabURL: "https://gl.example.com"}},
		"gitlab.com": {jam.ProjectRequisitioner{Role: "w", Connection: "con_gl", GitLab: &kit.GitLabTracker{Project: "acme/web"}},
			jam.ProjectRequisitioner{Role: "w", PullRequests: "con_gl"}},
	} {
		t.Run(name, func(t *testing.T) {
			in := tc.in
			if got := withoutTracker(in); got.NamesTracker() || *got != tc.want {
				t.Errorf("got %+v; want %+v", *got, tc.want)
			}
			if !tc.in.NamesTracker() {
				t.Errorf("the caller's block changed: %+v", tc.in)
			}
		})
	}
}
