package adminui

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
)

// workAPI is what a project's Work page reads and checks besides the store.
type workAPI struct {
	units           jam.UnitStore                // nil: the next key isn't known
	unitKeyProjects func(prefix string) []string // ConfigEnv's UnitKeyProjects; nil: no units have keys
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
		if err := jam.CheckWorkWrite(p, now, wk.units); err != nil {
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
