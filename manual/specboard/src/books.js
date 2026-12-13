// Books: the books of a request's worktree, the folders under
// metafore/books/ with a book.yml (markdown-books.md), and their pages in nav
// order, with the request applied (catalog.js), as the page tree shows them.
import { posix } from 'node:path'

const areaOf = (nav) => posix.dirname(nav) === '.' ? '' : posix.dirname(nav)

// tree is the books' pages in nav order, from catalog (a request's Catalog,
// as it last synced). Each book has its folder name (book), name, title and
// items: a nav heading ({heading}) or a page ({area, path, file, label,
// depth, flag}, path being the page's path in the book and file its path
// under metafore/books/); the pages no nav lists follow, under "Not in nav",
// and the pages the request removes, under "Removed" ({removed: true}).
// flag is the request's: new, changed or null. A book that doesn't load has
// no items and its error.
export function tree (catalog) {
  const flags = new Map([
    ...catalog.changes.changed.map((p) => [p, 'changed']),
    ...catalog.changes.added.map((p) => [p, 'new']),
  ])
  return [...catalog.books.keys()].map((book) => bookTree(book, catalog, flags))
}

// bookTree is a book's entry in tree(), from the book build's catalog() as
// catalog (a Catalog) last read it, so the tree has the book's pages and nav
// as the site with the request applied does: its nav files' pages in nav
// order (an item that links nowhere is a heading, but for one that links to
// a page the request removes, which shows under Removed only; a page's
// depth counts only the pages above it), then the pages no nav lists, then
// the pages the request removes.
function bookTree (book, catalog, flags) {
  const { catalog: c, error } = catalog.state(book)
  if (!c) return { book, name: null, title: book, areas: [], items: [], attachments: {}, error }
  const areas = c.book.nav.map(areaOf)
  const page = (path, depth, text) => ({
    area: areaOfPage(areas, path),
    path,
    file: `${book}/${path}`,
    // catalog() titles a nav entry with no text by its page's title, else its path.
    label: (text !== path && text) || c.pages.get(path).title || posix.basename(path, '.md'),
    depth,
    flag: flags.get(`${book}/${path}`) ?? null,
  })
  const removed = catalog.changes.removed.filter((r) => r.page.startsWith(`${book}/`))
  const gone = new Set(removed.map((r) => r.page.slice(book.length + 1)))
  const items = []
  const seen = new Set()
  const walk = (list, above) => {
    for (const it of list) {
      if (it.path) {
        if (!seen.has(it.path)) {
          seen.add(it.path)
          items.push(page(it.path, above + 1, it.title))
        }
        walk(it.items, above + 1)
        continue
      }
      if (it.url == null && !gone.has(it.missing)) items.push({ heading: it.title })
      walk(it.items, above)
    }
  }
  for (const nav of c.nav) walk(nav.items, 0)
  const rest = []
  for (const p of c.pages.keys()) if (!seen.has(p)) rest.push(page(p, 1))
  if (rest.length) items.push({ heading: 'Not in nav' }, ...rest)
  if (removed.length) {
    items.push({ heading: 'Removed' }, ...removed.map((r) => {
      const path = r.page.slice(book.length + 1)
      return { area: areaOfPage(areas, path), path, file: r.page, label: posix.basename(path, '.md'), depth: 1, flag: 'removed', removed: true }
    }))
  }
  // Prototypes: the .html files in each attachments/ folder, by the folder
  // its pages are in.
  const attachments = {}
  for (const f of c.files.keys()) {
    const m = /^(?:(.*)\/)?attachments\/([^/]+\.html)$/.exec(f)
    if (m) (attachments[m[1] ?? ''] ??= []).push(m[2])
  }
  return { book, name: c.book.name, title: c.book.title || c.book.name || book, areas, items, attachments }
}

// areaOfPage is the area a book path is in: the deepest area folder above it.
function areaOfPage (areas, path) {
  return areas.filter((a) => a === '' || path.startsWith(a + '/')).sort((a, b) => b.length - a.length)[0] ?? ''
}

