package books

// bookConfig is book.yml as ParseBookConfig reads it; the import checks
// book.yml, so its findings don't matter here, and what a bad one leaves
// out reads as empty.
func bookConfig(b Book) BookConfig {
	c, _ := ParseBookConfig(BookConfigFile, b.Config)
	return c
}

// BookTitle is book.yml's title, else the book's name.
func BookTitle(b Book) string {
	if t := bookConfig(b).Title; t != "" {
		return t
	}
	return b.Name
}

// NavFiles are the paths of a book's nav files, in book.yml's nav order;
// nav.md when book.yml names none.
func NavFiles(b Book) []string {
	if nav := bookConfig(b).Nav; len(nav) > 0 {
		return nav
	}
	return []string{"nav.md"}
}
