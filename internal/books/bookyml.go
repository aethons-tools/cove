package books

import "gopkg.in/yaml.v3"

// bookYML is the part of book.yml the books API reads.
type bookYML struct {
	Title string   `yaml:"title"`
	Nav   []string `yaml:"nav"`
}

func readBookYML(b Book) bookYML {
	var y bookYML
	_ = yaml.Unmarshal(b.Config, &y) // the import checks book.yml; a bad one reads as empty
	return y
}

// BookTitle is book.yml's title, else the book's name.
func BookTitle(b Book) string {
	if t := readBookYML(b).Title; t != "" {
		return t
	}
	return b.Name
}

// NavFiles are the paths of a book's nav files, in book.yml's nav order;
// nav.md when book.yml names none.
func NavFiles(b Book) []string {
	if nav := readBookYML(b).Nav; len(nav) > 0 {
		return nav
	}
	return []string{"nav.md"}
}
