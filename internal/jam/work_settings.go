package jam

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/aethons-tools/cove/internal/ident"
	"github.com/aethons-tools/cove/internal/jam/sessionctx"
)

// A project's work block (projects.md, "The work block"): the key prefix
// UnitStore.Create mints its units' keys with.

// workError is a 400 refusing a work block's key-prefix: msg for the
// plan's and the CLI's line, field's message for the console's field.
func workError(msg, field string) error {
	return &WriteError{Status: http.StatusBadRequest, Msg: "work.key-prefix: " + msg,
		Fields: sessionctx.FieldErrors{{Field: "keyPrefix", Message: field}}}
}

// normalizeKeyPrefix checks a work.key-prefix (trimmed): "" (none), or 1 to
// 10 capital letters or digits, starting with a letter.
func normalizeKeyPrefix(prefix string) (string, error) {
	prefix = strings.TrimSpace(prefix)
	if prefix != "" && !unitKeyPrefix.MatchString(prefix) {
		const rule = "1 to 10 capital letters or digits, starting with a letter"
		return "", workError(fmt.Sprintf("%q isn't %s", prefix, rule), rule)
	}
	return prefix, nil
}

// prepareSetProjectWork validates SetProjectWork: the project (a live one),
// its key prefix's syntax, and that no other project has the prefix. Whether
// another project's units have keys with it is CheckKeyPrefix's (the store
// doesn't hold the units). It returns the project to write. Caller holds mu.
func (m *memState) prepareSetProjectWork(project string, w ProjectWork) (Project, error) {
	p, ok := m.resolveProject(project)
	if !ok || p.Status == StatusRemoved {
		return Project{}, fmt.Errorf("%w: %q", ErrProjectNotFound, project)
	}
	prefix, err := normalizeKeyPrefix(w.KeyPrefix)
	if err != nil {
		return Project{}, err
	}
	for _, o := range m.projects {
		if prefix != "" && o.ID != p.ID && o.Status != StatusRemoved && o.Work.KeyPrefix == prefix {
			return Project{}, prefixTaken(o.Name, prefix)
		}
	}
	p = copyProject(p)
	p.Work = ProjectWork{KeyPrefix: prefix}
	return p, nil
}

func prefixTaken(other, prefix string) error {
	return workError(fmt.Sprintf("project %s has key prefix %s", other, prefix), "project "+other+" has it")
}

func prefixInUnits(other, prefix string) error {
	return workError(fmt.Sprintf("project %s's units have keys %s-<n>", other, prefix), "project "+other+"'s units have keys with it")
}

// CheckKeyPrefix refuses prefix for project (by name) when another
// project's units have keys with it, by unitKeyProjects (ConfigEnv's
// UnitKeyProjects; nil: none have).
func CheckKeyPrefix(project, prefix string, unitKeyProjects func(string) []string) error {
	if prefix == "" || unitKeyProjects == nil {
		return nil
	}
	for _, other := range unitKeyProjects(prefix) {
		if other != project {
			return prefixInUnits(other, prefix)
		}
	}
	return nil
}

// ProjectKeyPrefixes is UnitStore.KeyPrefixes's lookup over store: each
// live project's work.key-prefix.
func ProjectKeyPrefixes(store Store) UnitKeyPrefixes {
	return func(project ident.ID) (string, bool) {
		p, ok := store.GetProject(string(project))
		if !ok || p.Status == StatusRemoved || p.Work.KeyPrefix == "" {
			return "", false
		}
		return p.Work.KeyPrefix, true
	}
}

// UnitKeyProjects is ConfigEnv's UnitKeyProjects over units, each project
// named by store: by name, a removed one by id.
func UnitKeyProjects(store Store, units UnitStore) func(prefix string) []string {
	return func(prefix string) []string {
		var out []string
		for _, id := range units.KeyPrefixUse(prefix).Projects {
			n := string(id)
			if p, ok := store.GetProject(n); ok && p.Status != StatusRemoved {
				n = p.Name
			}
			out = append(out, n)
		}
		return out
	}
}

// ProjectUnitOwners is UnitStore.CheckOwners's check over store
// (work-unit-stream.md#the-state, "Owner"): user:<name> is a member of the
// project, and session:<name> one of its standing sessions, by name.
func ProjectUnitOwners(store Store) func(project ident.ID, owner string) bool {
	return func(project ident.ID, owner string) bool {
		kind, name, ok := strings.Cut(owner, ":")
		if !ok || name == "" {
			return false
		}
		switch kind {
		case "user":
			uid, ok := store.LookupName(ident.User, name)
			return ok && store.IsMember(project, uid)
		case "session":
			for _, s := range store.ListStandingSessions() {
				if s.ProjectID == project && s.Name == name {
					return true
				}
			}
		}
		return false
	}
}
