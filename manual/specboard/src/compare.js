// Compare: a topic's changed pages against goal, through the books' own
// comparison, standards/extensions/changes.js. changes.js is an Antora
// extension that compares two versions of a whole book; this runs it as
// Antora would (register, beforeProcess, contentClassified, each page's
// conversion, navigationBuilt) over a catalog of only the topic's changed
// pages, their goal versions (the version `base`) and each book's Changes
// page. So the change sites, their old text, anchors and previous and next
// links are changes.js's own, and so is what counts as a difference.
//
// Alongside the conversion, a tree processor of the server's own reads what
// changes.js found on each page, for the marks (marks.js): the blocks and
// sections it marked new (the role change-new), with their source lines, and
// where it put a site for removed text with nothing in its place.
//
// A Markdown book's pages go through the book build's own comparison
// instead (manual/bookbuild/changes/compare.js, the module of its changes
// plugin): compareMarkdown runs its compareBook over the topic's changed
// pages and the book's Changes page, and its comparePage on each page, for
// the blocks it found new or changed and where text went; renderCompared
// renders a page with its change sites, as the book build's render() does.
import { createRequire } from 'node:module'
import { join } from 'node:path'
import { pathToFileURL } from 'node:url'
import YAML from 'yaml'
import { BOOKBUILD, bookbuild, draftMermaid, extensions as renderExtensions, draftDiagrams, lineNumbers, markBroken, standard } from './render.js'

const require = createRequire(import.meta.url)
const loadAsciiDoc = require('@antora/asciidoc-loader')

// The version a page's goal text is under in the comparison's catalog.
export const BASE = 'base'
const SITE = /^<div class="change-site" id="([^"]+)"/

// isSite is whether a block is a change site's box changes.js added.
const isSite = (node) => node.getContext() === 'pass' && SITE.test(node.getSource?.() ?? '')

// view is the catalog changes.js and the extensions see: the topic's catalog
// for xrefs, images, includes and diagrams (a goal page's resolve as its
// page's do), and only the compared pages for changes.js.
function view (catalog, components, pages) {
  const goalOf = (ctx) => (ctx?.version === BASE ? { ...ctx, version: ctx.goal } : ctx)
  const own = {
    getComponents: () => components,
    getComponentVersion: (name, version) => components.find((c) => c.name === name)?.versions.find((v) => v.version === version) ?? null,
    getPages: (filter) => pages.filter((p) => !filter || filter(p)),
    resolveResource: (spec, ctx, ...rest) => catalog.resolveResource(spec, goalOf(ctx), ...rest),
    getByPath: (q) => catalog.getByPath(goalOf(q)),
  }
  return new Proxy(own, {
    get: (target, key) => key in target ? target[key] : typeof catalog[key] === 'function' ? catalog[key].bind(catalog) : catalog[key],
  })
}

// reader is the tree processor that reads what changes.js did to a page,
// into found: units, each block and section on the page from its own source
// ({line, section, mark, isNew, all, covered}: its line, its own change
// mark, whether changes.js marked it new, whether it is a section all of
// whose units are new, and whether it is in such a section); gone, the place
// of each site of removed text with nothing in its place ({before}: the line
// of the unit after it, or null at the end); title, whether the page title
// changed; and sites, the anchors of the page's change sites.
function reader (found) {
  return {
    register (registry) {
      registry.treeProcessor(function () {
        this.process((doc) => {
          const isNew = (node) => node.hasRole?.('change-new')
          // all is whether a section and every unit in it are new.
          const all = (section) => isNew(section) && section.getBlocks().every((b) => isSite(b) || (b.getContext() === 'preamble' ? b.getBlocks().every((x) => isSite(x) || isNew(x)) : b.getContext() === 'section' ? all(b) : isNew(b)))
          let pending = [] // the gone sites waiting for the next unit
          ;(function visit (node, covered) {
            for (const block of node.getBlocks()) {
              if (isSite(block)) {
                const html = block.getSource()
                found.sites.push(SITE.exec(html)[1])
                if (html.includes('class="change-gone"')) {
                  const g = { before: null }
                  found.gone.push(g)
                  pending.push(g)
                }
                // The old text of a changed page title: changes.js marks no
                // node for it.
                if (/<div class="change-old">.*?<h1 class="change-title">/s.test(html) && !html.includes('This page is new.')) found.title = true
                continue
              }
              if (block.getContext() === 'preamble') {
                visit(block, covered)
                continue
              }
              const loc = block.getSourceLocation?.()
              // A unit from an include has the lines of another file.
              const own = loc && loc.getFile() === doc.getAttribute('docfile')
              const line = own ? block.getLineNumber() : null
              if (line != null) {
                for (const g of pending) g.before = line
                pending = []
              }
              const section = block.getContext() === 'section'
              const whole = !covered && section && all(block)
              if (line != null) {
                found.units.push({ line, section, mark: block.getAttributes().change ?? null, isNew: !!isNew(block), all: whole, covered })
              }
              if (section) visit(block, covered || whole)
            }
          })(doc, false)
        })
      })
    },
  }
}

// compare runs changes.js over pages, the topic's changed pages and each
// book's Changes page: [{file, text, base}], text null for a removed page
// and base null for a new one. catalog is the topic's Catalog; nav, the
// pages' files in nav order. It returns, by file, the page's HTML with its
// change sites, and what changes.js found on it (see reader):
// {html, title, units, gone, titleChanged, sites}, for each page with text.
// diagrams is as for render; unmarked is changes.js's (error throws on a
// difference with no mark, as the books' build fails). convert, when given,
// are the files to convert: the others are only loaded, which anchors their
// sites for the links between sites, and have no html.
export function compare (catalog, { pages, nav = [], diagrams = null, unmarked = 'show', convert = null }) {
  const out = new Map()
  const components = []
  const files = []
  const byComponent = new Map()
  for (const p of pages) {
    // A page the catalog lacks yet waits for its sync; a removed one is gone
    // from it.
    const meta = catalog.page(p.file) ?? (p.text == null ? pageOf(catalog, p.file) : null)
    if (!meta) continue
    const book = catalog.books[meta.book]
    if (!book) continue
    let c = byComponent.get(book.name)
    if (!c) {
      const asciidoc = { ...book.asciidoc, attributes: { ...book.asciidoc.attributes }, extensions: [standard('internal-blocks.js'), draftDiagrams], sourcemap: true }
      c = { name: book.name, versions: [{ name: book.name, version: meta.src.version, asciidoc }, { name: book.name, version: BASE, asciidoc }] }
      byComponent.set(book.name, c)
      components.push(c)
    }
    const shape = (version, text) => ({
      path: meta.path,
      dirname: meta.dirname,
      src: { ...meta.src, path: p.file, version, goal: meta.src.version, mediaType: 'text/asciidoc' },
      pub: meta.pub,
      out: meta.out,
      contents: Buffer.from(text),
      file: p.file,
    })
    if (p.text != null) files.push({ file: p.file, page: shape(meta.src.version, p.text), current: true })
    if (p.base != null) files.push({ file: p.file, page: shape(BASE, p.base), current: false })
  }
  if (!components.length) return out
  const pageList = files.map((f) => f.page)
  const cat = view(catalog.catalog, components, pageList)
  const on = {}
  const versions = Object.fromEntries(components.map((c) => [c.versions[0].version, BASE]))
  standard('changes.js').register.call({ once: (event, fn) => { on[event] = fn }, require }, { config: { versions, unmarked } })
  const site = { extensions: [] }
  on.beforeProcess({ siteAsciiDocConfig: site })
  const changes = site.extensions[0]
  // As in the build, the pages load with the site's extensions, its change::
  // macro too.
  for (const c of components) c.versions[0].asciidoc.extensions.push(changes)
  on.contentClassified({ contentCatalog: cat })
  for (const f of files.filter((f) => f.current)) {
    const found = { units: [], gone: [], title: false, sites: [] }
    const book = components.find((c) => c.name === f.page.src.component).versions[0].asciidoc
    const doc = loadAsciiDoc(f.page, cat, {
      ...book,
      extensions: [...renderExtensions({ diagrams }), changes, reader(found)],
    })
    if (!convert || convert.includes(f.file)) f.page.contents = Buffer.from(doc.convert())
    else f.page.contents = Buffer.from('')
    f.page.asciidoc = { doctitle: doc.getDocumentTitle() ?? undefined }
    out.set(f.file, { ...found, docTitle: doc.getDocumentTitle() ?? null, page: f.page })
  }
  const order = new Map(nav.map((file, i) => [file, i]))
  for (const c of components) {
    const items = pageList
      .filter((p) => p.src.component === c.name && p.src.version !== BASE && p.pub)
      .sort((a, b) => (order.get(a.file) ?? order.size) - (order.get(b.file) ?? order.size))
      .map((p) => ({ content: p.file, url: p.pub.url, urlType: 'internal' }))
    c.versions[0].navigation = [{ items }]
  }
  on.navigationBuilt({ contentCatalog: cat })
  for (const [file, r] of out) {
    out.set(file, { html: r.page.contents.toString(), title: r.docTitle, units: r.units, gone: r.gone, titleChanged: r.title, sites: r.sites })
  }
  return out
}

// pageOf is what a page's catalog entry would be, for a page gone from the
// catalog (removed in the topic): its book, paths and src.
function pageOf (catalog, file) {
  const dir = Object.keys(catalog.books).find((b) => file.startsWith(b + '/'))
  const m = dir && /^modules\/([^/]+)\/pages\/(.+)$/.exec(file.slice(dir.length + 1))
  if (!m) return null
  const book = catalog.books[dir]
  return { book: dir, path: `modules/${m[1]}/pages/${m[2]}`, dirname: `modules/${m[1]}/pages`, src: { component: book.name, version: catalog.version, module: m[1], family: 'page', relative: m[2] }, pub: null, out: null }
}

// --- Markdown books

let markdownModule = null
// markdown is what compareMarkdown and renderCompared need of the book
// build: its changes module (comparePage, compareBook, CHANGES), its parser
// (parsePage, headings) and render(). A failed import is not kept.
export const markdown = () => (markdownModule ??= Promise.all([
  import(pathToFileURL(join(BOOKBUILD, 'changes', 'compare.js')).href),
  import(pathToFileURL(join(BOOKBUILD, 'lib', 'tree.js')).href),
  bookbuild(),
]).then(([changes, tree, { render }]) => ({ ...changes, parsePage: tree.parsePage, headings: tree.headings, render }))
  .catch((err) => {
    markdownModule = null
    throw err
  }))

const isChange = (node, type) => node.type === type && node.name === 'change'
const COMMENTS = /<!--[\s\S]*?-->/g

// layout reads a Markdown page's marks and units as the book build's
// comparison reads them (changes/compare.js, read): front, its front matter
// ({line, end, change}: lines 1-based) or null; units, its top-level blocks,
// a change container standing for the blocks in it ({line, end, start,
// heading (a heading's depth), container: the innermost change container
// it is in, or null}); containers, the change containers around them
// ({line, close (its closing fence's line, or null), id, parent, units:
// [unit index], nested: whether a change container is in it}); and leaves,
// the `::change` lines among them ({line, id, removed, at: the number of
// units before it}).
export function layout (mod, text) {
  const tree = mod.parsePage(text)
  const lines = text.split('\n')
  const out = { front: null, units: [], containers: [], leaves: [] }
  const visit = (children, container) => {
    for (const node of children) {
      const { start, end } = node.position
      if (node.type === 'yaml') {
        let change = null
        try { change = YAML.parse(node.value)?.change } catch {}
        out.front = { line: start.line, end: end.line, change: typeof change === 'string' ? change : null }
      } else if (node.type === 'html' && node.value.replace(COMMENTS, '').trim() === '') {
        continue
      } else if (isChange(node, 'containerDirective')) {
        // Its closing fence: a line of at least its opening's colons after
        // its last child (without one, it runs to the end of the page).
        const open = /^\s*(:*)/.exec(lines[start.line - 1])[1].length
        const fence = /^\s{0,3}(:{3,})\s*$/.exec(lines[end.line - 1] ?? '')
        const last = node.children.at(-1)?.position.end.line ?? start.line
        const close = fence && fence[1].length >= open && end.line > last ? end.line : null
        const c = { line: start.line, close, id: node.attributes?.id || null, parent: container, units: [], nested: false }
        if (container) container.nested = true
        out.containers.push(c)
        visit(node.children, c)
      } else if (isChange(node, 'leafDirective')) {
        out.leaves.push({ line: start.line, id: node.attributes?.id || null, removed: node.attributes?.removed ?? null, at: out.units.length })
      } else {
        for (let c = container; c; c = c.parent) c.units.push(out.units.length)
        out.units.push({ line: start.line, end: end.line, start: start.offset, heading: node.type === 'heading' ? node.depth : null, container })
      }
    }
  }
  visit(tree.children, null)
  return out
}

// compareMarkdown runs the book build's comparison over pages, the topic's
// changed pages in catalog's Markdown books and each book's Changes page:
// [{file, text, base}] as for compare. mod is markdown()'s. It returns
//   found: Map<file, {status, isNew, layout, changed: [unit index],
//     removed: [unit index], titleChanged, title, sites: [anchor]}>, for
//     each page with text but the Changes pages: what the comparison found
//     on it (changed, the units it found new or changed; removed, where
//     text went with nothing in its place, before the unit at that index);
//   sites: [{file, anchor, change, n, title}], the change sites, in each
//     book's nav order;
//   books: Map<book dir, compareBook's result>.
// unmarked is the comparison's (show: a difference with no mark is the
// change Not marked).
export function compareMarkdown (catalog, { pages, mod, unmarked = 'show' }) {
  const found = new Map()
  const sites = []
  const books = new Map()
  const byBook = new Map()
  for (const p of pages) {
    const dir = catalog.markdownDir(p.file)
    const cat = dir && catalog.markdown.get(dir)
    if (!cat) continue
    // Only the book's pages: not a nav, nor a file book.yml excludes.
    const path = p.file.slice(dir.length + 1)
    if (cat.book.nav.includes(path) || path.endsWith('/nav.md') || cat.book.exclude.some((x) => path.startsWith(x + '/'))) continue
    if (!byBook.has(dir)) byBook.set(dir, [])
    byBook.get(dir).push({ ...p, path })
  }
  for (const [dir, list] of byBook) {
    const cat = catalog.markdown.get(dir)
    const goal = { book: cat.book, pages: new Map(), nav: cat.nav }
    const base = { book: cat.book, pages: new Map(), nav: cat.nav }
    const trees = new Map()
    for (const p of list) {
      if (p.text != null) {
        const tree = mod.parsePage(p.text)
        trees.set(p.path, tree)
        goal.pages.set(p.path, { text: p.text, title: mod.headings(tree).title ?? cat.pages.get(p.path)?.title })
      }
      if (p.base != null) base.pages.set(p.path, { text: p.base })
    }
    const book = mod.compareBook(goal, base, { unmarked })
    books.set(dir, book)
    for (const s of book.sites) sites.push({ file: `${dir}/${s.file}`, anchor: s.anchor, change: s.change, n: s.n, title: s.title })
    for (const p of list) {
      if (p.text == null || p.path === mod.CHANGES) continue
      const r = mod.comparePage(p.text, p.base ?? null, { unmarked })
      const l = layout(mod, p.text)
      const index = new Map(l.units.map((u, i) => [u.start, i]))
      const changed = r.blocks.map((b) => index.get(b.start)).filter((i) => i != null)
      const title = l.units.findIndex((u) => u.heading === 1)
      found.set(p.file, {
        status: r.status ?? null,
        isNew: p.base == null,
        layout: l,
        changed,
        removed: r.removed.map((x) => l.units.filter((u) => u.start < x.offset).length),
        titleChanged: title >= 0 && changed.includes(title),
        title: goal.pages.get(p.path).title ?? null,
        sites: r.sites.map((s) => s.anchor),
      })
    }
  }
  return { found, sites, books }
}

// renderCompared renders the Markdown page file of catalog, with text as its
// source, compared with base (null for a new page), as the preview shows it:
// with its change sites, as renderMarkdown would render it otherwise
// (render.js). pages are the compared pages, for the book's comparison (the
// change sites' numbers and the Changes page's sections). It returns {title,
// html}.
export async function renderCompared (catalog, { file, text, base, pages, diagrams = false }) {
  const mod = await markdown()
  const { book, path } = catalog.markdownBook(file)
  // A draft's `mermaid` fences are `diagram` fences, in both versions.
  const draft = (t) => (diagrams || t == null ? t : draftMermaid(t))
  const { books } = compareMarkdown(catalog, { pages: pages.map((p) => ({ ...p, text: draft(p.text), base: draft(p.base) })), mod })
  const view = catalog.markdownView(file, draft(text))
  const out = await mod.render(view, path, {
    build: 'team',
    offsets: true,
    ...(diagrams && { diagrams: { missing_browser: 'note' } }),
    compare: { text: draft(base), book: books.get(book) },
  })
  return { title: out.title ?? null, html: markBroken(lineNumbers(out.html, text), out.messages).html }
}
