package books

import (
	"path"
	"slices"
	"strings"
)

// BookConfigFile is the file of a book that isn't a File: its config.
const BookConfigFile = "book.yml"

// CleanName is one path segment that names a folder.
func CleanName(s string) bool {
	return CleanPath(s) && !strings.Contains(s, "/")
}

// CleanPath is a relative, /-separated path that path.Clean leaves alone and
// that stays inside its folder.
func CleanPath(p string) bool {
	return p != "" && p != "." && path.Clean(p) == p && !path.IsAbs(p) &&
		p != ".." && !strings.HasPrefix(p, "../") && !strings.Contains(p, `\`)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
