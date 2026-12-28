package adminui

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
)

// workAPI is what a project's Work page reads and checks besides the store.
type workAPI struct {
	units           jam.UnitStore                // nil: the next key isn't known
	unitKeyProjects func(prefix string) []string // ConfigEnv's UnitKeyProjects; nil: no units have keys
	// live is the live Jam's store, whose project ids the units are keyed
	// by: a branch's scratch store gives its projects ids of its own. nil:
	// the handler's store is the live one.
	live jam.Store
}

// WithLiveProjects names the live Jam's store to a branch's handlers, so a
// project's Work page counts the units Jam holds for it (keyed by the live
// project's id) by the project's name.
func WithLiveProjects(live jam.Store) Option {
	return func(o *options) { o.liveProjects = live }
}

// liveID is the id the units of project p (as the handler's store holds
// it) are keyed by: the live project's of p's name, else p's own. A project
// renamed on the branch that cuts it over has no live project of its new
// name until the branch merges: liveID is then p's own, which keys none of
// its units, and the Tracker card counts 0 of them.
func (wk workAPI) liveID(p jam.Project) ident.ID {
	if wk.live != nil {
		if lp, ok := wk.live.GetProject(p.Name); ok && lp.Status != jam.StatusRemoved {
			return lp.ID
		}
	}
	return p.ID
}

// workOf fills out's work block from p: its key prefix, the key its next
// unit takes, and the tracker its block still names, with its units.
func (wk workAPI) workOf(p jam.Project, out *ProjectDetail) {
	out.KeyPrefix = p.Work.KeyPrefix
	if out.KeyPrefix != "" && wk.units != nil {
		out.NextKey = fmt.Sprintf("%s-%d", out.KeyPrefix, wk.units.KeyPrefixUse(out.KeyPrefix).Last+1)
	}
	if r := p.Requisitioner; r != nil && r.NamesTracker() {
		c := jam.CountProjectUnits(wk.units, wk.liveID(p))
		out.Tracker = &WorkTracker{Name: r.TrackerKind() + " " + r.TrackerScope(), Units: c.Tracked, Open: c.Open}
	}
}

// set replaces project's key prefix with f's, refused (at keyPrefix) as the
// config plan refuses it: malformed, another project's, the prefix of
// another project's units' keys, a change that would cut the project over
// (only a config apply runs one), or one that would strand its units
// (jam.CheckWorkWrite).
func (wk workAPI) set(store jam.Store, project string, f ProjectWorkSave) error {
	prefix := strings.TrimSpace(f.KeyPrefix)
	if p, ok := store.GetProject(project); ok {
		if err := jam.CheckKeyPrefix(p.Name, prefix, wk.unitKeyProjects); err != nil {
			return err
		}
		now := p
		now.Work = jam.ProjectWork{KeyPrefix: prefix}
		if err := jam.CheckWorkWrite(p, now, wk.units); err != nil {
			return workRefused(err)
		}
	}
	return store.SetProjectWork(project, jam.ProjectWork{KeyPrefix: prefix})
}

// cutover cuts project over from its tracker (work-cutover.md) in one
// write, so one commit on a branch: it sets f's key prefix and drops the
// tracker from the project's requisitioner block. The config plan shows
// the commit as the cutover, and the apply of the branch's merge runs it.
// A refusal of the prefix is at keyPrefix, as the plan refuses it; a
// project whose block names no tracker has nothing to cut over (409).
func (wk workAPI) cutover(store jam.Store, project string, f ProjectWorkSave) error {
	p, ok := store.GetProject(project)
	if !ok {
		return fmt.Errorf("%w: %q", jam.ErrProjectNotFound, project)
	}
	if p.Requisitioner == nil || !p.Requisitioner.NamesTracker() {
		return &jam.WriteError{Status: http.StatusConflict, Msg: "project " + p.Name + "'s requisitioner block names no tracker: there is nothing to cut over"}
	}
	prefix := strings.TrimSpace(f.KeyPrefix)
	if prefix == "" {
		return &jam.WriteError{Status: http.StatusBadRequest, Msg: "work.key-prefix: a cutover sets the project's key prefix",
			Fields: sessionctx.FieldErrors{{Field: "keyPrefix", Message: "a cutover needs one"}}}
	}
	if err := jam.CheckKeyPrefix(p.Name, prefix, wk.unitKeyProjects); err != nil {
		return err
	}
	// The work block first: the store refuses a malformed or taken prefix
	// before anything changes.
	if err := store.SetProjectWork(project, jam.ProjectWork{KeyPrefix: prefix}); err != nil {
		return err
	}
	return store.SetProjectRequisitioner(project, withoutTracker(*p.Requisitioner))
}

// withoutTracker is block r with its tracker dropped. A GitHub or GitLab
// tracker's connection becomes the pull-requests connection when the block
// names none (and a GitLab tracker's url its gitlab-url), so the PR
// watcher reads the same pull requests after the cutover.
func withoutTracker(r jam.ProjectRequisitioner) *jam.ProjectRequisitioner {
	switch {
	case r.GitHub != nil && r.PullRequests == "":
		r.PullRequests = r.Connection
	case r.GitLab != nil && (r.PullRequests == "" || r.PullRequests == r.Connection):
		r.PullRequests, r.GitLabURL = r.Connection, strings.TrimSpace(r.GitLab.URL)
	}
	r.Connection, r.Linear, r.GitHub, r.GitLab = "", nil, nil, nil
	return &r
}

// workRefused is a 400 for err at the key prefix's field.
func workRefused(err error) error {
	return &jam.WriteError{Status: http.StatusBadRequest, Msg: err.Error(),
		Fields: sessionctx.FieldErrors{{Field: "keyPrefix", Message: err.Error()}}}
}
