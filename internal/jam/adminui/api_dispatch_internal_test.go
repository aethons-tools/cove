package adminui

import (
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/kit"
)

// A saved GitLab block keeps its url and project through a Dispatch save,
// takes the page's labels, and drops done (a closed issue is done).
func TestDispatchFileKeepsGitLabBlock(t *testing.T) {
	st := jam.NewMemStore()
	gl, err := st.CreateConnection(jam.Connection{Kind: "gitlab", Name: "gl-acme", CredName: "gl-tok"})
	if err != nil {
		t.Fatal(err)
	}
	saved := &jam.ProjectRequisitioner{Role: "worker", MaxConcurrent: 1, Connection: gl.ID,
		GitLab: &kit.GitLabTracker{URL: "https://gl.example.com", Project: "acme/sub/board", DispatchLabelPrefix: "dispatch:",
			States: defaultStates("gitlab")}}
	dispatch, done := "go:", "Done"
	f := dispatchFile(st, saved, DispatchSave{DispatchLabel: &dispatch, States: &DispatchStatesSave{Done: &done}})
	if f.Linear != nil || f.GitHub != nil || f.GitLab == nil {
		t.Fatalf("file = %+v; want only a gitlab block", f)
	}
	if g := *f.GitLab; g.URL != "https://gl.example.com" || g.Project != "acme/sub/board" || g.DispatchLabelPrefix != "go:" ||
		g.States.Ready != "status:ready" || g.States.Done != "" {
		t.Errorf("gitlab block = %+v", g)
	}
	if tf, ok := trackerFieldsOf(saved); !ok || tf.dispatch != "dispatch:" || tf.states.Blocked != "status:blocked" {
		t.Errorf("trackerFieldsOf = %+v, %v", tf, ok)
	}
}
