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
// project's Work page checks a write against the units Jam holds for it
// (keyed by the live project's id), found by the project's name.
func WithLiveProjects(live jam.Store) Option {
	return func(o *options) { o.liveProjects = live }
}

// liveID is the id the units of project p (as the handler's store holds
// it) are keyed by: the live project's of p's name, else p's own. A project
// new or renamed on the branch has no live project of its name until the
// branch merges, and no units.
func (wk workAPI) liveID(p jam.Project) ident.ID {
	if wk.live != nil {
		if lp, ok := wk.live.GetProject(p.Name); ok && lp.Status != jam.StatusRemoved {
			return lp.ID
		}
	}
	return p.ID
}

// workOf fills out's work block from p: its key prefix and the key its next
// unit takes.
func (wk workAPI) workOf(p jam.Project, out *ProjectDetail) {
	out.KeyPrefix = p.Work.KeyPrefix
	if out.KeyPrefix != "" && wk.units != nil {
		out.NextKey = fmt.Sprintf("%s-%d", out.KeyPrefix, wk.units.KeyPrefixUse(out.KeyPrefix).Last+1)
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
		was := p
		was.ID = wk.liveID(p) // CheckWorkWrite counts the units of was.ID
		if err := jam.CheckWorkWrite(was, now, wk.units); err != nil {
			return workRefused(err)
		}
	}
	return store.SetProjectWork(project, jam.ProjectWork{KeyPrefix: prefix})
}

// workRefused is a 400 for err at the key prefix's field.
func workRefused(err error) error {
	return &jam.WriteError{Status: http.StatusBadRequest, Msg: err.Error(),
		Fields: sessionctx.FieldErrors{{Field: "keyPrefix", Message: err.Error()}}}
}
