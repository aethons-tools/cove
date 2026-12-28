package tree

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const (
	pathA = "usage/jam/a.md"
	pathB = "usage/b.md"
)

// linkPages builds a.md (two "Zoom" headings), b.md and help/c.md, parsed
// without link resolution, under one counter.
func linkPages(t *testing.T, aBody string) (a, b, c *Page, pages Pages) {
	t.Helper()
	ids := &Counter{}
	a, _ = FromMarkdown("architecture", "# A\n\n## Zoom\n\n## Zoom\n\n"+aBody, ids, nil)
	b, _ = FromMarkdown("architecture", "# B\n\ntext\n", ids, nil)
	c, _ = FromMarkdown("help", "# C\n", ids, nil)
	return a, b, c, Pages{a.ID: a, b.ID: b, c.ID: c}
}

// linkPaths is the files' paths of linkPages' pages: a at pathA, b at pathB,
// and c at c.md.
func linkPaths(pages Pages) PagePaths {
	out := PagePaths{}
	for id, p := range pages {
		out[id] = map[string]string{"A": pathA, "B": pathB, "C": "c.md"}[p.Title]
	}
	return out
}

// firstLinkHref returns the href and attrs of the first link in a's last paragraph.
func lastLink(t *testing.T, p *Page) map[string]any {
	t.Helper()
	para := p.Doc.Content[len(p.Doc.Content)-1]
	for _, n := range para.Content {
		if n.Type == TypeTitleLink {
			return n.Attrs
		}
		for _, m := range n.Marks {
			if m.Type == MarkLink {
				return m.Attrs
			}
		}
	}
	t.Fatalf("no link in %s", indent(t, para))
	return nil
}

func TestResolveLinks(t *testing.T) {
	_, b, c, _ := linkPages(t, "x\n")
	tests := []struct {
		name, md string
		want     func(a *Page) string
	}{
		{"sibling dir is dead", "[t](b.md)", func(a *Page) string { return "b.md" }},
		{"up one", "[t](../b.md)", func(*Page) string { return "page:" + b.ID }},
		{"own slug", "[t](#zoom-1)", func(a *Page) string { return "page:" + a.ID + "#" + a.Doc.Content[2].ID() }},
		{"own file and slug", "[t](a.md#zoom)", func(a *Page) string { return "page:" + a.ID + "#" + a.Doc.Content[1].ID() }},
		{"other book", "[t](../../../help/c.md)", func(*Page) string { return "page:" + c.ID }},
		{"external", "[t](https://x/y.md)", func(*Page) string { return "https://x/y.md" }},
		{"page href", "[t](page:p9)", func(*Page) string { return "page:p9" }},
		{"title link", "[](../b.md)", func(*Page) string { return "page:" + b.ID }},
		{"escaped", "[t](..%2Fb.md)", func(*Page) string { return "page:" + b.ID }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, _, _, pages := linkPages(t, tt.md+"\n")
			ResolveFileLinks(a, pathA, PagesResolver(pages, linkPaths(pages)))
			if got, want := lastLink(t, a)["href"], tt.want(a); got != want {
				t.Errorf("href = %v, want %v", got, want)
			}
		})
	}
	t.Run("title survives", func(t *testing.T) {
		a, _, _, pages := linkPages(t, "[t](../b.md \"The B\")\n")
		ResolveFileLinks(a, pathA, PagesResolver(pages, linkPaths(pages)))
		if got := lastLink(t, a); got["title"] != "The B" || !strings.HasPrefix(got["href"].(string), "page:") {
			t.Errorf("attrs = %v", got)
		}
	})
}

func TestResolveLinksKeepsWhatItCannotResolve(t *testing.T) {
	t.Run("dead", func(t *testing.T) {
		a, _, _, pages := linkPages(t, "[t](nope.md)\n")
		ps := ResolveFileLinks(a, pathA, PagesResolver(pages, linkPaths(pages)))
		if got := lastLink(t, a)["href"]; got != "nope.md" {
			t.Errorf("href = %v", got)
		}
		if len(ps) != 1 || ps[0].Code != "dead-link" || ps[0].Level != "info" || ps[0].Page != a.ID || ps[0].Node == "" {
			t.Errorf("problems = %+v", ps)
		}
	})
	t.Run("fragment", func(t *testing.T) {
		a, b, _, pages := linkPages(t, "[t](../b.md#gone)\n")
		ps := ResolveFileLinks(a, pathA, PagesResolver(pages, linkPaths(pages)))
		l := lastLink(t, a)
		if l["href"] != "page:"+b.ID || l["fragment"] != "gone" {
			t.Errorf("attrs = %v", l)
		}
		if len(ps) != 1 || ps[0].Code != "link-fragment" || ps[0].Level != "info" {
			t.Errorf("problems = %+v", ps)
		}
	})
	t.Run("node id fragment", func(t *testing.T) {
		_, b, _, _ := linkPages(t, "x\n")
		a, _, _, pages := linkPages(t, "[t](../b.md#"+b.Doc.Content[1].ID()+")\n")
		ResolveFileLinks(a, pathA, PagesResolver(pages, linkPaths(pages)))
		l := lastLink(t, a)
		if l["fragment"] != nil || !strings.HasSuffix(l["href"].(string), "#"+pages[pageIDOf(pages, "b")].Doc.Content[1].ID()) {
			t.Errorf("attrs = %v", l)
		}
	})
	t.Run("html", func(t *testing.T) {
		a, _, _, pages := linkPages(t, "[t](x.html)\n")
		ps := ResolveFileLinks(a, pathA, PagesResolver(pages, linkPaths(pages)))
		if got := lastLink(t, a)["href"]; got != "x.html" || len(ps) != 0 {
			t.Errorf("href = %v, problems = %+v", got, ps)
		}
	})
	t.Run("leaves the books", func(t *testing.T) {
		a, _, _, pages := linkPages(t, "[t](../../../../x.md)\n")
		ps := ResolveFileLinks(a, pathA, PagesResolver(pages, linkPaths(pages)))
		if got := lastLink(t, a)["href"]; got != "../../../../x.md" || len(ps) != 1 || ps[0].Code != "dead-link" {
			t.Errorf("href = %v, problems = %+v", got, ps)
		}
	})
}

func TestResolveLinksIsIdempotent(t *testing.T) {
	a, _, _, pages := linkPages(t, "[t](../b.md) [u](#zoom-1) [v](../b.md#gone) [](../b.md)\n")
	res := PagesResolver(pages, linkPaths(pages))
	ResolveFileLinks(a, pathA, res)
	first, _ := json.Marshal(a)
	if ps := ResolveFileLinks(a, pathA, res); len(ps) != 0 {
		t.Errorf("second call: %+v", ps)
	}
	if second, _ := json.Marshal(a); string(first) != string(second) {
		t.Errorf("second call changed the page:\n%s\n%s", first, second)
	}

	// A dead link is still dead: it is reported again, the same one.
	d, _, _, pages := linkPages(t, "[t](nope.md)\n")
	one := ResolveFileLinks(d, pathA, PagesResolver(pages, linkPaths(pages)))
	two := ResolveFileLinks(d, pathA, PagesResolver(pages, linkPaths(pages)))
	if len(one) != 1 || !reflect.DeepEqual(one, two) {
		t.Errorf("dead link: %+v then %+v", one, two)
	}
}

func TestRelativeLinks(t *testing.T) {
	a, b, c, pages := linkPages(t, "x\n")
	links := RelativeLinks(a, pages, linkPaths(pages))
	b.Doc.Content = append(b.Doc.Content, &Node{Type: TypeParagraph, Attrs: map[string]any{"id": "n99"}})
	tests := []struct {
		page, node, want string
		ok               bool
	}{
		{a.ID, "", "a.md", true},
		{a.ID, a.Doc.Content[2].ID(), "#zoom-1", true},
		{b.ID, "", "../b.md", true},
		{c.ID, "", "../../../help/c.md", true},
		{b.ID, "n99", "../b.md#n99", true},
		{b.ID, b.Doc.Content[0].ID(), "../b.md#b", true},
		{"p404", "", "", false},
	}
	for _, tt := range tests {
		got, ok := links(tt.page, tt.node)
		if got != tt.want || ok != tt.ok {
			t.Errorf("(%s, %s) = %q, %v; want %q, %v", tt.page, tt.node, got, ok, tt.want, tt.ok)
		}
	}
}

func TestFromMarkdownWithResolver(t *testing.T) {
	const body = "[t](../b.md) [u](#zoom-1) [v](../b.md#gone) [w](nope.md) [](../b.md)\n"
	_, _, _, pages := linkPages(t, "x\n")
	res := PagesResolver(pages, linkPaths(pages))
	src := "# A\n\n## Zoom\n\n## Zoom\n\n" + body
	with, wp := FromMarkdown("architecture", src, &Counter{N: 100}, res)
	without, np := FromMarkdown("architecture", src, &Counter{N: 100}, nil)
	np = append(np, ResolveLinks(without, res)...)
	if !reflect.DeepEqual(with.Doc, without.Doc) {
		t.Errorf("docs differ:\n%s\n%s", indent(t, with.Doc), indent(t, without.Doc))
	}
	if !reflect.DeepEqual(wp, np) {
		t.Errorf("problems differ: %+v vs %+v", wp, np)
	}
}

func pageIDOf(pages Pages, title string) string {
	for id, p := range pages {
		if p.Title == strings.ToUpper(title) {
			return id
		}
	}
	return ""
}

func TestPagesResolverPage(t *testing.T) {
	r := PagesResolver(Pages{
		"p2": {ID: "p2", Book: "help"},
		"p1": {ID: "p1", Book: "help"},
		"p3": {ID: "p3", Book: "help"},
		"p4": nil,
		"p5": {ID: "p5", Book: "help"}, // no path: no file names it
	}, PagePaths{"p1": "a.md", "p2": "a.md", "p3": "b.md", "p4": "c.md"})
	for _, tt := range []struct {
		book, path, want string
		ok               bool
	}{
		{"help", "a.md", "p1", true}, // the smaller id of two
		{"help", "b.md", "p3", true},
		{"help", "c.md", "", false},
		{"usage", "a.md", "", false},
	} {
		if got, ok := r.Page(tt.book, tt.path); got != tt.want || ok != tt.ok {
			t.Errorf("Page(%s, %s) = %q, %v; want %q, %v", tt.book, tt.path, got, ok, tt.want, tt.ok)
		}
	}
}

// A book page's Markdown reads its links and images from its book, not its
// path (books-tree.md, "Links"): Markdown to tree to Markdown keeps book-root
// image paths and page: links, and a relative .md link is dead.
func TestBookPageLinksRoundTrip(t *testing.T) {
	ids := &Counter{}
	other, _ := FromMarkdown("help", "# Other\n\n## Part\n", ids, nil)
	part := other.Doc.Content[1].ID()
	tests := []struct {
		name, md, href, src string
		dead                bool
	}{
		{name: "book-root image", md: "![A](images/x.png)\n", src: "images/x.png"},
		{name: "book-root image in a folder", md: "![A](concepts/pics/y.png \"T\")\n", src: "concepts/pics/y.png"},
		{name: "dead .md link", md: "See [x](x.md).\n", href: "x.md", dead: true},
		{name: "dead .md link to its own path", md: "See [me](page.md#top).\n", href: "page.md#top", dead: true},
		{name: "page link", md: "See [o](page:" + other.ID + ").\n", href: "page:" + other.ID},
		{name: "page and node link", md: "See [o](page:" + other.ID + "#" + part + ").\n", href: "page:" + other.ID + "#" + part},
		{name: "file link", md: "Get [it](files/guide.pdf).\n", href: "files/guide.pdf"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, probs := FromMarkdown("help", tt.md, ids, nil)
			for _, pr := range probs {
				t.Errorf("FromMarkdown: %+v", pr)
			}
			probs = ResolveLinks(p, IDLinks(Pages{p.ID: p, other.ID: other}))
			if dead := len(probs) == 1 && probs[0].Code == "dead-link" && probs[0].Level == "info"; dead != tt.dead || (!tt.dead && len(probs) > 0) {
				t.Errorf("ResolveLinks problems = %+v; want a dead-link info: %v", probs, tt.dead)
			}
			if tt.src != "" {
				if got := p.Doc.Content[0].AttrString("src"); got != tt.src {
					t.Errorf("src = %q; want %q", got, tt.src)
				}
			} else if got := lastLink(t, p)["href"]; got != tt.href {
				t.Errorf("href = %v; want %q", got, tt.href)
			}
			if got := ToMarkdown(p, MarkdownOptions{}); got != tt.md {
				t.Errorf("ToMarkdown = %q; want %q", got, tt.md)
			}
		})
	}
}

// A same-page #slug resolves to the page's node, and is written back as #slug.
func TestBookPageSlugLinkRoundTrip(t *testing.T) {
	md := "# T\n\n## Part two\n\nSee [it](#part-two).\n"
	p, _ := FromMarkdown("help", md, &Counter{}, nil)
	if probs := ResolveLinks(p, IDLinks(Pages{p.ID: p})); len(probs) > 0 {
		t.Errorf("ResolveLinks: %+v", probs)
	}
	if got, want := lastLink(t, p)["href"], "page:"+p.ID+"#"+p.Doc.Content[1].ID(); got != want {
		t.Errorf("href = %v; want %q", got, want)
	}
	if got := ToMarkdown(p, MarkdownOptions{}); got != md {
		t.Errorf("ToMarkdown = %q; want %q", got, md)
	}
}

// A file of a project's old Markdown books reads its images from its own
// directory, and FilePath writes them back there.
func TestMarkdownFileImageRoundTrip(t *testing.T) {
	md := "![A](../images/x.png)\n"
	p, probs := FromMarkdownFile("help", "concepts/page.md", md, &Counter{})
	if len(probs) > 0 {
		t.Fatalf("FromMarkdownFile: %+v", probs)
	}
	if got := p.Doc.Content[0].AttrString("src"); got != "images/x.png" {
		t.Errorf("src = %q; want images/x.png", got)
	}
	if got := ToMarkdown(p, MarkdownOptions{FilePath: "concepts/page.md"}); got != md {
		t.Errorf("ToMarkdown = %q; want %q", got, md)
	}
	if got := ToMarkdown(p, MarkdownOptions{}); got != "![A](images/x.png)\n" {
		t.Errorf("ToMarkdown from the book's root = %q", got)
	}
	if probs := RoundTrip(md, p, nil, MarkdownOptions{FilePath: "concepts/page.md"}); len(probs) > 0 {
		t.Errorf("RoundTrip: %+v", probs)
	}
	if _, probs := FromMarkdown("help", md, &Counter{}, nil); len(probs) != 1 || probs[0].Code != "unsupported-markdown" {
		t.Errorf("a book page's ../ image: %+v; want it to leave its book", probs)
	}
}

// A file of the old books reads its file links from its own folder and
// stores them from the book's root; FilePath writes them back.
func TestMarkdownFileLinksRoundTrip(t *testing.T) {
	md := "Get [g](guide.pdf), [x](../files/x.pdf?v=1#p), [o](../../out.pdf), [p](b.md) and [](https://x/y.pdf).\n"
	p, probs := FromMarkdownFile("help", "concepts/page.md", md, &Counter{})
	if len(probs) != 1 || probs[0].Code != "dead-link" || probs[0].Level != "info" || probs[0].Node == "" {
		t.Errorf("problems = %+v; want one dead-link info for the link out of the book", probs)
	}
	var got []string
	for _, n := range p.Doc.Content[0].Content {
		if n.Type == TypeTitleLink {
			got = append(got, n.AttrString("href"))
		}
		for _, m := range n.Marks {
			if m.Type == MarkLink {
				got = append(got, m.Attrs["href"].(string))
			}
		}
	}
	want := []string{"concepts/guide.pdf", "files/x.pdf?v=1#p", "../../out.pdf", "b.md", "https://x/y.pdf"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("hrefs = %q; want %q", got, want)
	}
	if got := ToMarkdown(p, MarkdownOptions{FilePath: "concepts/page.md"}); got != md {
		t.Errorf("ToMarkdown = %q; want %q", got, md)
	}
	if probs := RoundTrip(md, p, nil, MarkdownOptions{FilePath: "concepts/page.md"}); len(probs) > 0 {
		t.Errorf("RoundTrip: %+v", probs)
	}
}

// On a book page, a relative path is read from the book's root, so a leading
// .. leaves the book even when it climbs back in.
func TestBookPagePathsLeavingTheBook(t *testing.T) {
	p, probs := FromMarkdown("help", "![A](../help/img/a.png)\n", &Counter{}, nil)
	if len(probs) != 1 || probs[0].Code != "unsupported-markdown" || p.Doc.Content[0].Type != TypeHTMLBlock {
		t.Errorf("image: %+v; want unsupported-markdown", probs)
	}
	p, probs = FromMarkdown("help", "See [f](../other/f.pdf).\n", &Counter{}, nil)
	if len(probs) != 1 || probs[0].Code != "dead-link" || probs[0].Level != "info" || probs[0].Node != p.Doc.Content[0].ID() {
		t.Errorf("file link: %+v; want a dead-link info on its paragraph", probs)
	}
	if got := lastLink(t, p)["href"]; got != "../other/f.pdf" {
		t.Errorf("href = %v; want it kept as written", got)
	}
}

// FileHrefFromRoot reads a relative file path from the page's folder and
// names it from the book's root; anything else stays as written.
func TestFileHrefFromRoot(t *testing.T) {
	for _, c := range []struct {
		page, href, want string
		leaves           bool
	}{
		{"concepts/deep/page.md", "../attachments/x.html", "concepts/attachments/x.html", false},
		{"inbox/composer.md", "../attachments/x.html", "attachments/x.html", false},
		{"concepts/page.md", "guide.pdf?v=1#p", "concepts/guide.pdf?v=1#p", false},
		{"concepts/page.md", "./a%20b.pdf", "concepts/a%20b.pdf", false},
		{"start.md", "attachments/x.html", "attachments/x.html", false},
		{"concepts/page.md", "../../out.pdf", "../../out.pdf", true},
		{"concepts/page.md", "b.md#s", "b.md#s", false},
		{"concepts/page.md", "page:p9#n1", "page:p9#n1", false},
		{"concepts/page.md", "https://x.test/y.pdf", "https://x.test/y.pdf", false},
		{"concepts/page.md", "/abs.pdf", "/abs.pdf", false},
		{"concepts/page.md", "#top", "#top", false},
		{"concepts/page.md", "", "", false},
	} {
		got, leaves := FileHrefFromRoot(c.page, c.href)
		if got != c.want || leaves != c.leaves {
			t.Errorf("FileHrefFromRoot(%q, %q) = %q, %v; want %q, %v", c.page, c.href, got, leaves, c.want, c.leaves)
		}
	}
}
