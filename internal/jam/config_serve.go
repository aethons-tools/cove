package jam

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
)

// ServeHostKeys are the dotted serve-config paths that belong to one host.
// This is the one table; the docs (serve.md) mirror it.
var ServeHostKeys = []string{"listen", "admin-listen", "ui-hosts", "ui-origins", "dev-identity", "tls",
	"admin-tls", "store-postgres", "state-dir", "credentials-file", "secret-stores", "pool.store", "previews.tls",
	"destinations.tls",
	// The followed config repo can't live in the repo it names.
	"config"}

// LaterFileHostKeys are the host keys the first of two or more serve configs
// (a Jam's jam.yml) may not set even as a default: a dev-identity default
// would skip sign-in on every host that doesn't override it, and the config
// repo can't name itself.
var LaterFileHostKeys = []string{"dev-identity", "config"}

// ServeConfigDiff is the result of comparing a repo's portable serve config
// with the running serve's.
type ServeConfigDiff struct {
	State string   `json:"state"` // same | differs | absent | unknown
	Keys  []string `json:"keys,omitempty"`
}

// MergeServeConfigs deep-copies docs and merges them in order: maps merge by
// key, scalars and lists replace.
func MergeServeConfigs(docs ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, d := range docs {
		mergeInto(out, d)
	}
	return out
}

func mergeInto(dst, src map[string]any) {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				mergeInto(dm, sm)
				continue
			}
		}
		dst[k] = deepCopyAny(v)
	}
}

func deepCopyAny(v any) any {
	switch t := v.(type) {
	case map[string]any:
		m := make(map[string]any, len(t))
		for k, e := range t {
			m[k] = deepCopyAny(e)
		}
		return m
	case []any:
		s := make([]any, len(t))
		for i, e := range t {
			s[i] = deepCopyAny(e)
		}
		return s
	}
	return v
}

func lookupPath(doc map[string]any, path string) bool {
	cur := doc
	parts := strings.Split(path, ".")
	for i, p := range parts {
		v, ok := cur[p]
		if !ok {
			return false
		}
		if i == len(parts)-1 {
			return true
		}
		if cur, ok = v.(map[string]any); !ok {
			return false
		}
	}
	return false
}

// HostKeyRefusals returns one refusal per LaterFileHostKeys key set in doc,
// the first of two or more serve configs. Any other host key there is a
// default a later file may override.
func HostKeyRefusals(file string, doc map[string]any) []string {
	var out []string
	for _, k := range LaterFileHostKeys {
		if lookupPath(doc, k) {
			out = append(out, fmt.Sprintf("%s: %s is a host key that only a later file may set", file, k))
		}
	}
	return out
}

// PortableServeConfig deep-copies doc minus the host keys. A map emptied by
// the removal is dropped.
func PortableServeConfig(doc map[string]any) map[string]any {
	return ServeConfigWithout(doc, ServeHostKeys)
}

// ServeConfigWithout deep-copies doc minus the dotted paths keys. A map
// emptied by the removal is dropped.
func ServeConfigWithout(doc map[string]any, keys []string) map[string]any {
	out := deepCopyAny(doc).(map[string]any)
	for _, k := range keys {
		deletePath(out, strings.Split(k, "."))
	}
	return out
}

// LayeredHostKeys are the dotted host-key paths a serve reading docs in order
// doesn't take from the first: LaterFileHostKeys, and the leaf paths a later
// doc sets under a host key. A path the later docs set to a non-map, or to a
// map where the first doc has a non-map, is listed whole. The rest, when the
// first doc sets them, are defaults the serve uses.
func LayeredHostKeys(docs ...map[string]any) []string {
	first := map[string]any{}
	if len(docs) > 0 && docs[0] != nil {
		first = docs[0]
	}
	later := MergeServeConfigs(docs[min(1, len(docs)):]...)
	out := []string{}
	for _, k := range ServeHostKeys {
		lv, ok := valueAt(later, k)
		switch {
		case slices.Contains(LaterFileHostKeys, k):
			out = append(out, k)
		case ok:
			fv, _ := valueAt(first, k)
			out = appendLaterPaths(out, k, fv, lv)
		}
	}
	return out
}

// appendLaterPaths appends the leaf paths under path that later sets, where
// first is the first doc's value there: path itself unless both are maps.
func appendLaterPaths(out []string, path string, first, later any) []string {
	lm, lok := later.(map[string]any)
	fm, fok := first.(map[string]any)
	if !lok || (first != nil && !fok) || len(lm) == 0 {
		return append(out, path)
	}
	for _, k := range slices.Sorted(maps.Keys(lm)) {
		out = appendLaterPaths(out, path+"."+k, fm[k], lm[k])
	}
	return out
}

// valueAt is doc's value at the dotted path.
func valueAt(doc map[string]any, path string) (any, bool) {
	var cur any = doc
	for _, p := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		if cur, ok = m[p]; !ok {
			return nil, false
		}
	}
	return cur, true
}

func deletePath(m map[string]any, parts []string) {
	if len(parts) == 1 {
		delete(m, parts[0])
		return
	}
	sub, ok := m[parts[0]].(map[string]any)
	if !ok {
		return
	}
	deletePath(sub, parts[1:])
	if len(sub) == 0 {
		delete(m, parts[0])
	}
}

// DiffServeConfig returns the sorted dotted leaf paths at which repo and
// running differ. A map present on one side only contributes each of its leaf
// paths; nil means no difference. jam.yml's operator-notes is not a serve
// setting (the planner applies it as the Jam's notes), so it never differs.
func DiffServeConfig(repo, running map[string]any) []string {
	var out []string
	strip := func(m map[string]any) map[string]any {
		if _, ok := m[jamNotesKey]; !ok {
			return m
		}
		m = maps.Clone(m)
		delete(m, jamNotesKey)
		return m
	}
	diffInto("", strip(repo), strip(running), &out)
	sort.Strings(out)
	return out
}

func diffInto(prefix string, a, b map[string]any, out *[]string) {
	keys := map[string]bool{}
	for k := range a {
		keys[k] = true
	}
	for k := range b {
		keys[k] = true
	}
	for k := range keys {
		path := prefix + k
		av, aok := a[k]
		bv, bok := b[k]
		am, aIsMap := av.(map[string]any)
		bm, bIsMap := bv.(map[string]any)
		switch {
		case aok && bok && aIsMap && bIsMap:
			diffInto(path+".", am, bm, out)
		case aok && !bok && aIsMap:
			diffInto(path+".", am, nil, out)
		case !aok && bok && bIsMap:
			diffInto(path+".", nil, bm, out)
		case aok && bok:
			if !reflect.DeepEqual(av, bv) {
				*out = append(*out, path)
			}
		default:
			*out = append(*out, path)
		}
	}
}
