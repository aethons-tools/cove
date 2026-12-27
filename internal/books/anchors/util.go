package anchors

import "sort"

// goesRound reports whether id is among the ids before(id) leads to.
func goesRound(id string, before func(string) []string) bool {
	seen := map[string]bool{}
	todo := append([]string(nil), before(id)...)
	for len(todo) > 0 {
		b := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if b == id {
			return true
		}
		if seen[b] {
			continue
		}
		seen[b] = true
		todo = append(todo, before(b)...)
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
