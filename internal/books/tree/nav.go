package tree

import "fmt"

// WithNavIDs is a copy of nav in which each entry with no id has a fresh one
// from ids, in pre-order; ok is false when ids gave none (books.md, "A book's
// settings").
func WithNavIDs(nav []NavEntry, ids IDs) (out []NavEntry, ok bool) {
	ok = true
	var fill func(es []NavEntry) []NavEntry
	fill = func(es []NavEntry) []NavEntry {
		if es == nil {
			return nil
		}
		out := make([]NavEntry, len(es))
		for i, e := range es {
			if e.ID == "" {
				if e.ID = ids.Next(); e.ID == "" {
					ok = false
				}
			}
			e.Children = fill(e.Children)
			out[i] = e
		}
		return out
	}
	return fill(nav), ok
}

// NavMissingIDs reports whether an entry of nav has no id.
func NavMissingIDs(nav []NavEntry) bool {
	for _, e := range nav {
		if e.ID == "" || NavMissingIDs(e.Children) {
			return true
		}
	}
	return false
}

// CheckNavIDs refuses a nav with an id that isn't a node id, or one id on
// two entries. An entry with no id passes: WithNavIDs gives it one.
func CheckNavIDs(nav []NavEntry) error {
	seen := map[string]bool{}
	var walk func(es []NavEntry) error
	walk = func(es []NavEntry) error {
		for _, e := range es {
			if e.ID != "" {
				if !idRE.MatchString(e.ID) {
					return fmt.Errorf("the nav entry id %q isn't an id (n…)", e.ID)
				}
				if seen[e.ID] {
					return fmt.Errorf("the nav gives two entries the id %s", e.ID)
				}
				seen[e.ID] = true
			}
			if err := walk(e.Children); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(nav)
}

// CheckNavEntries refuses a nav with an entry that names no page and no URL
// and has no title: it can't place anything, and landing it would empty the
// book's nav where it stands. An entry with a title and neither is a heading.
func CheckNavEntries(nav []NavEntry) error {
	for _, e := range nav {
		if e.Page == "" && e.URL == "" && e.Title == "" {
			return fmt.Errorf("a nav entry names no page and no url, and has no title: give it page (a page id), url, or title for a heading")
		}
		if err := CheckNavEntries(e.Children); err != nil {
			return err
		}
	}
	return nil
}

// AddNavIDs adds nav's entry ids to ids.
func AddNavIDs(ids map[string]bool, nav []NavEntry) {
	for _, e := range nav {
		if e.ID != "" {
			ids[e.ID] = true
		}
		AddNavIDs(ids, e.Children)
	}
}

// CheckNavIDsKnown is CheckNavIDs, and refuses an id that isn't in known:
// an entry keeps an id Jam gave, and a new one has none (WithNavIDs gives it
// one), so an id stays unique in the project.
func CheckNavIDsKnown(nav []NavEntry, known map[string]bool) error {
	if err := CheckNavIDs(nav); err != nil {
		return err
	}
	var walk func(es []NavEntry) error
	walk = func(es []NavEntry) error {
		for _, e := range es {
			if e.ID != "" && !known[e.ID] {
				return fmt.Errorf("the nav entry id %s isn't one Jam gave this nav: leave a new entry's id out", e.ID)
			}
			if err := walk(e.Children); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(nav)
}

// CarryNavIDs is a copy of nav in which each entry with no id takes the id
// of an entry of from for the same page (or, with no page, the same URL and
// title) that nav doesn't use yet; the rest stay without one. Landing uses
// it so a nav edit written before its book's entries had ids keeps them.
func CarryNavIDs(from, nav []NavEntry) []NavEntry {
	used := map[string]bool{}
	var mark func(es []NavEntry)
	mark = func(es []NavEntry) {
		for _, e := range es {
			if e.ID != "" {
				used[e.ID] = true
			}
			mark(e.Children)
		}
	}
	mark(nav)
	free := map[[3]string][]string{}
	var index func(es []NavEntry)
	index = func(es []NavEntry) {
		for _, e := range es {
			if e.ID != "" && !used[e.ID] {
				k := navKey(e)
				free[k] = append(free[k], e.ID)
			}
			index(e.Children)
		}
	}
	index(from)
	var carry func(es []NavEntry) []NavEntry
	carry = func(es []NavEntry) []NavEntry {
		if es == nil {
			return nil
		}
		out := make([]NavEntry, len(es))
		for i, e := range es {
			if k := navKey(e); e.ID == "" && len(free[k]) > 0 {
				e.ID, free[k] = free[k][0], free[k][1:]
			}
			e.Children = carry(e.Children)
			out[i] = e
		}
		return out
	}
	return carry(nav)
}

// navKey is what CarryNavIDs matches entries by.
func navKey(e NavEntry) [3]string {
	if e.Page != "" {
		return [3]string{e.Page}
	}
	return [3]string{"", e.URL, e.Title}
}
