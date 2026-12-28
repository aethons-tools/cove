package adminui

import (
	"testing"

	"github.com/aethons-tools/cove/internal/jam"
)

// A Dispatch save keeps the saved block's fields it leaves out.
func TestDispatchFileKeepsSavedFields(t *testing.T) {
	st := jam.NewMemStore()
	gl, err := st.CreateConnection(jam.Connection{Kind: "gitlab", Name: "gl-acme", CredName: "gl-tok"})
	if err != nil {
		t.Fatal(err)
	}
	saved := &jam.ProjectRequisitioner{Role: "worker", MaxConcurrent: 1, PullRequests: gl.ID, GitLabURL: "https://gl.example.com"}
	f := dispatchFile(st, saved, DispatchSave{MaxConcurrent: new(4)})
	want := jam.RequisitionerFile{Role: "worker", MaxConcurrent: 4, PullRequests: "gl-acme", GitLabURL: "https://gl.example.com"}
	if f != want {
		t.Errorf("file = %+v; want %+v", f, want)
	}
}
