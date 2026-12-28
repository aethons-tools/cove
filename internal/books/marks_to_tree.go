package books

import (
	"fmt"
	"slices"
	"sort"
	"strings"

	"github.com/aethons-tools/cove/internal/books/anchors"
	"github.com/aethons-tools/cove/internal/books/tree"
	"gopkg.in/yaml.v3"
)

// TreeSet is a project's books as MarksToTree gives them, what SwitchToTree stores.
type TreeSet struct {
	Books    []TreeBook
	Pages    []tree.Page   // sorted by book, then path
	Files    []File        // Path is "<folder>/<path in the book>"
	Requests []TreeRequest // sorted by id
}

// MarksToTree is the one-time move of a marks set onto block trees
// (books.md, "The block model"; the design's "Conversion"). set.Requests holds
// every request, open or closed. ids gives every id. Error-level problems mean
// the set mustn't be switched.
//
// It converts the books (their settings, as-is pages, nav and files), checks
// that every page renders back to the text it came from, and turns each
// request into a TreeRequest (requestsToTree).
func MarksToTree(set Set, ids tree.IDs) (TreeSet, []tree.Problem) {
	var out TreeSet
	var problems []tree.Problem
	bookFiles := slices.Clone(set.Books)
	sort.SliceStable(bookFiles, func(i, j int) bool { return bookFiles[i].Folder < bookFiles[j].Folder })

	// 1. Books.
	for _, b := range bookFiles {
		file := b.Folder + "/" + BookConfigFile
		cfg, findings := ParseBookConfig(file, b.Config)
		for _, f := range findings {
			problems = append(problems, tree.Problem{Level: "error", Code: "bad-book", Message: file + ": " + f.Message})
		}
		out.Books = append(out.Books, TreeBook{
			Folder: b.Folder, Name: cfg.Name, Title: BookTitle(b.Book), Label: b.Label})
	}

	// 2. Pages, pass 1: each as-is page, its links as written.
	var srcs []pageText
	for _, b := range bookFiles {
		isPage, files := BookPages(b.Book), sortedFiles(b.Files)
		for _, f := range files {
			if isPage(f.Path) {
				srcs = append(srcs, pageText{b.Folder, f.Path, b.Label, anchors.StripMarks(string(f.Data))})
			}
		}
	}
	list, pages, found := parseTreePages(srcs, ids)
	problems = append(problems, found...)

	// 3. Pages, pass 2: links to page ids.
	resolver := tree.PagesResolver(pages)
	for _, p := range list {
		problems = append(problems, prefixed(p, tree.ResolveLinks(p, resolver))...)
	}

	for i, b := range bookFiles {
		// 4. Nav.
		navs := NavFiles(b.Book)
		byPath := map[string]File{}
		for _, f := range b.Files {
			byPath[f.Path] = f
		}
		for _, f := range sortedFiles(b.Files) {
			if IsNav(f.Path) && !slices.Contains(navs, f.Path) {
				problems = append(problems, tree.Problem{Level: "info", Code: "nav-entry",
					Message: fmt.Sprintf("%s/%s: book.yml doesn't name this nav file, so it is dropped", b.Folder, f.Path)})
			}
		}
		for _, navPath := range navs {
			f, ok := byPath[navPath]
			if !ok {
				continue
			}
			entries, navProblems := navEntries(b.Folder, navPath, anchors.StripMarks(string(f.Data)), resolver, pages)
			out.Books[i].Nav = append(out.Books[i].Nav, entries...)
			problems = append(problems, navProblems...)
		}

		// 5. Files.
		isPage := BookPages(b.Book)
		for _, f := range sortedFiles(b.Files) {
			switch {
			case f.Path == BookConfigFile || f.Path == ".manifest" || IsNav(f.Path) || slices.Contains(navs, f.Path):
				continue
			case IsPage(f.Path) && !isPage(f.Path):
				problems = append(problems, tree.Problem{Level: "info", Code: "excluded-page",
					Message: fmt.Sprintf("%s/%s: the book excludes this page, so it is kept as a file", b.Folder, f.Path)})
			case isPage(f.Path):
				continue
			}
			out.Files = append(out.Files, File{Path: b.Folder + "/" + f.Path, Data: f.Data})
		}
	}

	// 6. Round trip.
	for i, p := range list {
		problems = append(problems, roundTripErrors(p, srcs[i].text, resolver, pages)...)
	}
	for _, p := range list {
		out.Pages = append(out.Pages, *p)
	}

	// 7. Requests.
	reqs, found2 := requestsToTree(set, out, ids)
	out.Requests = reqs
	problems = append(problems, found2...)

	// 8. Team-only areas: book.yml's internal_areas become internal: true on
	// the pages (books.md, "Pages without paths"). Last, so the round trip
	// and the requests' edits see the pages as written.
	areas := map[string][]string{}
	for _, b := range bookFiles {
		areas[b.Folder] = internalAreas(b.Book)
	}
	markInternal(&out, areas)
	return out, problems
}

// internalAreas is book.yml's internal_areas: the folders of the book's
// team-only pages, which the block model marks on each page instead.
func internalAreas(b Book) []string {
	var y struct {
		Areas []string `yaml:"internal_areas"`
	}
	_ = yaml.Unmarshal(b.Config, &y)
	return y.Areas
}

// inArea reports whether page path p is under one of areas.
func inArea(p string, areas []string) bool {
	for _, a := range areas {
		a = strings.Trim(a, "/")
		if a != "" && strings.HasPrefix(p, a+"/") {
			return true
		}
	}
	return false
}

// markInternal sets internal: true in the front matter of each page of ts
// under one of its book's areas (by folder), and gives each open request
// that adds a page under one, or moves a page there (an as-is page not
// internal already, or one it adds), a front edit setting internal: true on
// it after its edits, unless it sets the page's internal field itself.
func markInternal(ts *TreeSet, areas map[string][]string) {
	byID := tree.Pages{}
	for i := range ts.Pages {
		p := &ts.Pages[i]
		if inArea(p.Path, areas[p.Book]) {
			p.Front = setInternal(p.Front)
		}
		byID[p.ID] = p
	}
	for i := range ts.Requests {
		r := &ts.Requests[i]
		if !r.State.Open() {
			continue
		}
		// A page whose internal field the request sets already is left as it
		// is; a page the request adds can be moved by it too.
		done, added := map[string]bool{}, map[string]string{}
		for _, e := range r.Edits {
			if e.Op == tree.OpFront && e.Field == "internal" {
				done[e.Page] = true
			}
		}
		var extra []tree.Edit
		for _, e := range r.Edits {
			if e.Op == tree.OpAddPage {
				added[e.Page] = e.Book
			}
			if e.Op != tree.OpAddPage && e.Op != opMovePage || done[e.Page] {
				continue
			}
			p, book := byID[e.Page], e.Book
			if book == "" && p != nil {
				book = p.Book
			} else if book == "" {
				book = added[e.Page]
			}
			if !inArea(e.Path, areas[book]) {
				continue
			}
			if e.Op == opMovePage && (p == nil && added[e.Page] == "" || p != nil && p.Internal()) {
				continue
			}
			done[e.Page] = true
			v := "true"
			// FillBase leaves an added page's edit with no base, as its page
			// has no front matter.
			extra = append(extra, tree.FillBase(byID, tree.Edit{Op: tree.OpFront, Page: e.Page, Field: "internal", Value: &v}))
		}
		r.Edits = append(r.Edits, extra...)
	}
}

// opMovePage is a stored edit of an open request from before move-page was
// gone (a page moves by a nav edit now); tree.Apply refuses one.
const opMovePage = "move-page"

// setInternal is front with internal: true: an internal field is set where
// it is, else the field is added last.
func setInternal(front []tree.Field) []tree.Field {
	out := slices.Clone(front)
	if i := slices.IndexFunc(out, func(f tree.Field) bool { return f.Key == "internal" }); i >= 0 {
		out[i].Value = "true"
		return out
	}
	return append(out, tree.Field{Key: "internal", Value: "true"})
}

// pageText is one as-is page's text: the source of a tree page.
type pageText struct {
	book, path, label, text string
}

// parseTreePages converts each page's text, in order, with its links as
// written, and gives the pages their frozen labels. It returns them in
// order and by id, with FromMarkdownFile's problems.
func parseTreePages(srcs []pageText, ids tree.IDs) ([]*tree.Page, tree.Pages, []tree.Problem) {
	var list []*tree.Page
	pages := tree.Pages{}
	var problems []tree.Problem
	for _, s := range srcs {
		p, found := tree.FromMarkdownFile(s.book, s.path, s.text, ids)
		p.Label = PageLabel(s.label, s.path, s.text)
		list = append(list, p)
		pages[p.ID] = p
		problems = append(problems, prefixed(p, found)...)
	}
	return list, pages, problems
}

// roundTripErrors renders p back and compares it with text (the design's
// "Conversion", step 3). Each problem tree.RoundTrip gives keeps its code,
// is raised to an error, and starts its message with the page's
// <folder>/<path>: a reformat a person may accept elsewhere (round-trip-text)
// blocks the switch here.
func roundTripErrors(p *tree.Page, text string, resolver tree.LinkResolver, pages tree.Pages) []tree.Problem {
	found := tree.RoundTrip(text, p, resolver, tree.MarkdownOptions{Links: tree.RelativeLinks(p, pages), RelativeToFile: true})
	for i := range found {
		found[i].Level = "error"
	}
	return prefixed(p, found)
}

// prefixed starts each problem's message with the page's <folder>/<path>.
func prefixed(p *tree.Page, found []tree.Problem) []tree.Problem {
	for i := range found {
		found[i].Message = p.Book + "/" + p.Path + ": " + found[i].Message
	}
	return found
}

// sortedFiles is files in path order.
func sortedFiles(files []File) []File {
	out := slices.Clone(files)
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// navEntries reads a nav file as the book's entries: the first bullet list's
// items, each with the page or URL of its link and its nested list as
// children. An entry whose link names no page, or a page of another book
// (pages are the resolver's, by id), is dropped with an info: a book's nav
// names only its own pages (ValidateTree). One with children loses only its
// link: it stays, as a group of them. A link to a part of a page names the
// page, with an info.
func navEntries(folder, navPath, text string, resolver tree.LinkResolver, pages tree.Pages) ([]NavEntry, []tree.Problem) {
	// A scratch counter: the nav page's ids are thrown away, and so are its
	// problems and dead-link infos (a dropped entry gives nav-entry).
	p, _ := tree.FromMarkdownFile(folder, navPath, text, &tree.Counter{})
	tree.ResolveLinks(p, resolver)
	var problems []tree.Problem
	where := folder + "/" + navPath
	info := func(format string, args ...any) {
		problems = append(problems, tree.Problem{Level: "info", Code: "nav-entry", Message: where + ": " + fmt.Sprintf(format, args...)})
	}
	var list func(n *tree.Node) []NavEntry
	list = func(n *tree.Node) []NavEntry {
		var out []NavEntry
		for _, item := range n.Content {
			var e NavEntry
			titled := false
			dead := "" // why the entry's link can't stay
			for _, c := range item.Content {
				switch c.Type {
				case tree.TypeParagraph:
					if titled {
						continue
					}
					titled = true
					e.Title = strings.TrimSpace(tree.HeadingText(c))
					href := firstLink(c)
					switch {
					case strings.HasPrefix(href, "page:"):
						var part bool
						e.Page, _, part = strings.Cut(strings.TrimPrefix(href, "page:"), "#")
						if pg := pages[e.Page]; pg == nil || pg.Book != folder {
							dead = "links a page of another book, which a book's nav can't name"
						} else if part {
							info("the entry %q links a part of a page, but a nav entry names a whole page, so it links the page", e.Title)
						}
					case href == "":
					case strings.Contains(href, ":") || strings.HasPrefix(href, "/"):
						e.URL = href
					default:
						dead = fmt.Sprintf("links %q, which names no page", href)
					}
				case tree.TypeBulletList:
					e.Children = append(e.Children, list(c)...)
				}
			}
			switch {
			case dead == "":
				out = append(out, e)
			case len(e.Children) > 0:
				info("the entry %q %s, so its link is dropped; it stays as a group of its entries", e.Title, dead)
				e.Page, e.URL = "", ""
				out = append(out, e)
			default:
				info("the entry %q %s, so it is dropped", e.Title, dead)
			}
		}
		return out
	}
	for _, n := range p.Doc.Content {
		if n.Type == tree.TypeBulletList {
			return list(n), problems
		}
	}
	return nil, problems
}

// firstLink is the href of the first link in a paragraph.
func firstLink(n *tree.Node) string {
	for _, c := range n.Content {
		for _, m := range c.Marks {
			if m.Type == tree.MarkLink {
				s, _ := m.Attrs["href"].(string)
				return s
			}
		}
	}
	return ""
}
