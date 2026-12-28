package adminui

import (
	"fmt"
	"strings"

	"github.com/aethons-tools/cove/internal/jam"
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
// config plan refuses it: malformed, another project's, or the prefix of
// another project's units' keys.
func (wk workAPI) set(store jam.Store, project string, f ProjectWorkSave) error {
	prefix := strings.TrimSpace(f.KeyPrefix)
	if p, ok := store.GetProject(project); ok {
		if err := jam.CheckKeyPrefix(p.Name, prefix, wk.unitKeyProjects); err != nil {
			return err
		}
	}
	return store.SetProjectWork(project, jam.ProjectWork{KeyPrefix: prefix})
}
