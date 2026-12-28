package codehosttest

import (
	"cmp"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

// GLProjectID is the fake project's numeric id, which its pipelines name.
const GLProjectID = 4242

// GLUser is a GitLab account in the fake.
type GLUser struct {
	ID       int64
	Username string
}

func (u GLUser) json() any {
	if u.ID == 0 {
		return nil
	}
	return map[string]any{"id": u.ID, "username": u.Username}
}

// GLMergeRequest is one merge request in the fake project: State opened,
// merged, closed or locked, By who merged or closed it, SHA its head
// commit, and Pipeline its head pipeline's id (0: none).
type GLMergeRequest struct {
	IID      int
	Title    string
	State    string // "": opened
	By       GLUser
	SHA      string
	Pipeline int64
	// OldMerge names who merged it in merged_by only, as a GitLab older
	// than merge_user does.
	OldMerge bool
}

// GLJob is one job of a pipeline in the fake project.
type GLJob struct {
	Name, Status string
	AllowFailure bool
}

// GLPipeline is one pipeline in the fake project.
type GLPipeline struct {
	ID     int64
	SHA    string
	Status string
	Jobs   []GLJob
}

// AddMergeRequest adds or replaces a merge request.
func (g *GitLab) AddMergeRequest(m GLMergeRequest) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.mrs == nil {
		g.mrs = map[int]*GLMergeRequest{}
	}
	g.mrs[m.IID] = &m
}

// SetApprovers sets who approves merge request iid now.
func (g *GitLab) SetApprovers(iid int, users ...GLUser) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.approvers == nil {
		g.approvers = map[int][]GLUser{}
	}
	g.approvers[iid] = slices.Clone(users)
}

// SetPipeline adds or replaces a pipeline.
func (g *GitLab) SetPipeline(p GLPipeline) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.pipelines == nil {
		g.pipelines = map[int64]*GLPipeline{}
	}
	p.Jobs = slices.Clone(p.Jobs)
	g.pipelines[p.ID] = &p
}

// MRWebURL is merge request iid's page.
func (g *GitLab) MRWebURL(iid int) string {
	return g.srv.URL + "/" + g.Project + "/-/merge_requests/" + strconv.Itoa(iid)
}

// route is the rest of path under the fake project, which GitLab
// addresses by its URL-escaped full path or its numeric id ("": not
// under it).
func (g *GitLab) route(path string) string {
	for _, id := range []string{url.PathEscape(g.Project), strconv.Itoa(GLProjectID)} {
		if rest, ok := strings.CutPrefix(path, "/api/v4/projects/"+id+"/"); ok {
			return rest
		}
	}
	return ""
}

// mergeRequest serves GET /projects/:id/merge_requests/:iid and its
// /approvals.
func (g *GitLab) mergeRequest(w http.ResponseWriter, seg []string) {
	iid, _ := strconv.Atoi(seg[0])
	m, ok := g.mrs[iid]
	switch {
	case !ok:
		writeJSON(w, http.StatusNotFound, msg("404 Not found"))
	case len(seg) == 1:
		out := map[string]any{"iid": m.IID, "title": m.Title, "state": cmp.Or(m.State, "opened"), "web_url": g.MRWebURL(m.IID),
			"sha": m.SHA, "merge_user": nil, "merged_by": nil, "closed_by": nil, "head_pipeline": nil}
		switch m.State {
		case "merged":
			out["merged_by"] = m.By.json()
			if !m.OldMerge {
				out["merge_user"] = m.By.json()
			}
		case "closed":
			out["closed_by"] = m.By.json()
		}
		if p, ok := g.pipelines[m.Pipeline]; ok {
			out["head_pipeline"] = g.pipelineJSON(p)
		}
		writeJSON(w, http.StatusOK, out)
	case len(seg) == 2 && seg[1] == "approvals":
		by := []map[string]any{}
		for _, u := range g.approvers[iid] {
			by = append(by, map[string]any{"user": u.json()})
		}
		writeJSON(w, http.StatusOK, map[string]any{"approved_by": by})
	default:
		writeJSON(w, http.StatusNotFound, msg("404 Not found"))
	}
}

func (g *GitLab) pipelineJSON(p *GLPipeline) map[string]any {
	return map[string]any{"id": p.ID, "project_id": GLProjectID, "sha": p.SHA, "status": p.Status,
		"web_url": g.srv.URL + "/" + g.Project + "/-/pipelines/" + strconv.FormatInt(p.ID, 10)}
}

// pipeline serves GET /projects/:id/pipelines/:id and its /jobs, paginated.
func (g *GitLab) pipeline(w http.ResponseWriter, r *http.Request, seg []string) {
	id, _ := strconv.ParseInt(seg[0], 10, 64)
	p, ok := g.pipelines[id]
	switch {
	case !ok:
		writeJSON(w, http.StatusNotFound, msg("404 Not found"))
	case len(seg) == 1:
		writeJSON(w, http.StatusOK, g.pipelineJSON(p))
	case len(seg) == 2 && seg[1] == "jobs":
		var all []map[string]any
		for _, j := range p.Jobs {
			all = append(all, map[string]any{"name": j.Name, "status": j.Status, "allow_failure": j.AllowFailure})
		}
		writePage(w, r.URL.Query(), g.PerPage, all)
	default:
		writeJSON(w, http.StatusNotFound, msg("404 Not found"))
	}
}
