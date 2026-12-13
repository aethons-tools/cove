// site(options): writes a site from a list of books, each with the branches to
// build and the version each branch is (book-build.md, "The site"): each
// version of a book in <book>/<version>/, a start page per book, a 404.html,
// book.css and book.js in _/, catalog.json at the root, and, on the team site
// only, Pagefind's search index in pagefind/ and, from the repository's
// metafore/, map.json and requests.json at the root (metafore-map.md). The customer build drops
// team-only pages, areas, nav headings left empty, and the files only they
// use, and fails on a leak (manual.md, "Marking content internal"). Both
// builds fail on inline script or style in a page they write. With requests,
// the working tree's versions are built with the requests applied
// (requests/overlay.js), their changes marked, and a Requests page that links
// each request's pages.
import fs from 'node:fs'
import os from 'node:os'
import path, { posix } from 'node:path'
import { fileURLToPath } from 'node:url'
import { catalog, isPage, readPage } from './catalog.js'
import { render } from './render.js'
import { isInternal, parsePage, walk } from './lib/tree.js'
import { dropInternal } from './plugins/internal.js'
import { external, resolve } from './plugins/links.js'
import * as teamLayout from './layouts/team.js'
import * as customerLayout from './layouts/customer.js'
import { redirect } from './layouts/common.js'
import { overlay } from './requests/overlay.js'
import { BOOKS, REQUESTS, model } from './requests/model.js'
import { MAP, pageLabel, readMap } from './metafore/map.js'

const UI = fileURLToPath(new URL('ui/', import.meta.url))
const CHANGES = 'changes.md'
const REQUESTS_PAGE = 'requests.md'
const LABELS = { released: 'Released', next: 'Next', goal: 'Goal' }

// site writes the site into options.out and returns {messages: [{level, file,
// line, message, book?, version?}], errors}: the site failed when errors > 0.
// A message's file is its page's path in its book (with book and version),
// or, for a check on the HTML written, the page's path in the site.
// options:
//   books: [{dir, branches: [{ref?, version, prerelease?}]}]: a branch with no
//     ref is the working tree; a version is a prerelease unless it is
//     `released`. A book's versions are listed in this order.
//   build: 'team' (default) or 'customer'
//   out: the folder to write the site into
//   title: the site's title (default: the first book's title), as
//     protophor.yml's site.title gives the team site's (config.js)
//   base: the site's path on its host, for 404.html (default '/')
//   back: {text, href}, the link at the top of each customer page, as
//     protophor.yml's site.customer.back gives it (default: none)
//   diagrams: render()'s diagrams option
//   unmarked: how Goal shows a difference from Next with no change mark:
//     'error' (default) or 'show', as Not marked (changes.js); a Goal built
//     with requests isn't compared with Next
//   pagefind: async (out) => messages, which indexes the team site (default:
//     Pagefind's own)
//   layouts: {team, customer}, each {page(ctx), notFound(ctx)} (default: layouts/)
//   requests: [id] or 'all': builds each branch with no ref with those
//     requests applied, and marked (overlay()), and a Requests page; each
//     book's dir must then be <repository>/metafore/books/<book>. A request
//     left out is a warning.
//   root: the repository, whose working tree's metafore/map.yml (readMap())
//     the team site publishes as map.json, and its requests' states
//     (model()) as requests.json; a map error is an error. Without root,
//     neither file.
export async function site (options) {
  const temps = [] // the overlaid books' folders
  try {
    return await writeSite(options, temps)
  } finally {
    for (const dir of temps) fs.rmSync(dir, { recursive: true, force: true })
  }
}

async function writeSite (options, temps) {
  const build = options.build ?? 'team'
  if (build !== 'team' && build !== 'customer') throw new Error(`site: build must be team or customer, not ${build}`)
  const out = options.out
  const layout = (options.layouts ?? { team: teamLayout, customer: customerLayout })[build]
  const base = options.base ?? '/'
  const messages = []
  const written = new Map() // site path: HTML
  // Each site is a build of its own: diagrams.js warns of a missing Chrome
  // once for each diagrams object.
  const diagrams = { ...options.diagrams }

  const overlays = options.requests && { ids: options.requests, temps, done: new Map() }
  const books = readBooks(options.books, messages, overlays)
  const siteInfo = { title: options.title ?? books[0]?.title ?? 'Books', back: options.back ?? null }
  if (overlays && !overlays.done.size) messages.push({ level: 'warning', file: REQUESTS, line: 1, message: 'no version is the working tree: no requests applied' })
  const names = new Set()
  for (const b of books) {
    if (names.has(b.name)) messages.push({ level: 'error', file: 'book.yml', line: 1, book: b.name, message: `two books named ${b.name}` })
    names.add(b.name)
    for (const v of b.versions) plan(b, v, build, messages)
  }

  const pages = []
  for (const b of books) {
    for (const v of b.versions) {
      const next = b.versions.find((x) => x.name === 'next')
      for (const p of v.published) {
        const opts = { build, diagrams, ...(v.overlay && { overlay: v.overlay }) }
        // Goal's changes: each Goal page against its Next page (changes.js).
        // A version with requests applied marks their changes itself.
        if (v.name === 'goal' && next && !v.overlay) opts.compare = { text: next.catalog.pages.get(p)?.text ?? '', ...(options.unmarked && { unmarked: options.unmarked }) }
        const r = await render(v.catalog, p, opts)
        messages.push(...r.messages.map((m) => ({ ...m, book: b.name, version: v.name })))
        if (build === 'customer') messages.push(...changesLinks(v.catalog, p).map((m) => ({ ...m, book: b.name, version: v.name })))
        for (const f of r.files) v.files.add(f)
        v.rendered.set(p, r)
        pages.push({ book: b.name, version: v.name, path: p, label: pageLabel(v.catalog.book.label, v.catalog.pages.get(p).id), title: r.title, url: `/${b.name}/${v.name}/${html(p)}` })
      }
    }
  }

  for (const b of books) {
    for (const v of b.versions) {
      const dir = `${b.name}/${v.name}`
      for (const f of [...v.files].sort()) write(out, `${dir}/${f}`, v.catalog.files.get(f).read())
      for (const [p, r] of v.rendered) {
        written.set(`${dir}/${html(p)}`, layout.page(layoutContext({ site: siteInfo, books, book: b, version: v, path: p, rendered: r, build })))
      }
      if (!v.published.has('index.md') && v.start) {
        written.set(`${dir}/index.html`, redirect({ href: html(v.start), title: b.title, root: '../../' }))
      }
    }
    const first = defaultVersion(b)
    if (first?.start) written.set(`${b.name}/index.html`, redirect({ href: `${first.name}/${html(first.start)}`, title: b.title, root: '../' }))
  }
  const home = books.map((b) => ({ b, v: defaultVersion(b) })).find(({ v }) => v?.start)
  written.set('index.html', redirect({
    href: home ? `${home.b.name}/${home.v.name}/${html(home.v.start)}` : '404.html',
    title: siteInfo.title,
    root: ''
  }))
  written.set('404.html', layout.notFound({ site: siteInfo, base }))

  for (const [p, text] of written) {
    messages.push(...checkHtml(text, { customer: build === 'customer' }).map((m) => ({ ...m, file: p })))
    write(out, p, text)
  }
  for (const f of ['book.css', 'book.js']) write(out, `_/${f}`, fs.readFileSync(path.join(UI, f)))
  write(out, 'catalog.json', JSON.stringify({
    books: books.map((b) => ({ name: b.name, title: b.title, versions: b.versions.map((v) => ({ name: v.name, prerelease: v.prerelease })) })),
    pages
  }, null, 2) + '\n')

  if (build === 'team' && options.root) {
    const { map, problems } = readMap(options.root)
    messages.push(...problems.map((p) => ({ level: p.level, file: MAP, line: p.line, message: p.message })))
    if (map) write(out, 'map.json', JSON.stringify(map, null, 2) + '\n')
    write(out, 'requests.json', JSON.stringify({ requests: Object.fromEntries(model(options.root).states) }, null, 2) + '\n')
  }
  if (build === 'team') messages.push(...await (options.pagefind ?? pagefind)(out))
  return { messages, errors: messages.filter((m) => m.level === 'error').length }
}

// readBooks reads each book's catalog on each of its branches, skipping, with
// a warning, a branch the book is missing from or that isn't there, and, with
// an error, one where the book can't be read (a bad book.yml, a git error).
// With overlays, a branch with no ref is the book with the requests applied.
function readBooks (list, messages, overlays) {
  const books = []
  for (const { dir, branches } of list) {
    const versions = []
    for (const { ref, version, prerelease } of branches) {
      let c, o
      try {
        if (overlays && !ref) o = overlaid(dir, overlays, messages)
        c = catalog(o?.dir ?? dir, { ref })
      } catch (e) {
        // A book that isn't there is a warning; any other failure, such as a
        // book that can't take the requests, an error.
        messages.push({ level: e.missing ? 'warning' : 'error', file: dir, line: 1, version, message: `skipped: ${e.message.split('\n')[0]}` })
        continue
      }
      // The catalog reads the text applied; the pages render the text marked.
      for (const [p, page] of o ? c.pages : []) page.text = o.marked.get(p) ?? page.text
      messages.push(...c.messages.map((m) => ({ ...m, book: c.book.name, version })))
      versions.push({ name: version, label: LABELS[version] ?? version, prerelease: prerelease ?? version !== 'released', catalog: c, ...(o && { overlay: { titles: o.titles }, requests: o.requests }) })
    }
    if (versions.length) books.push({ name: versions[0].catalog.book.name, title: versions[0].catalog.book.title, versions })
  }
  return books
}

// overlaid writes the book in dir with overlays.ids applied (overlay(), once
// for each repository) into a temporary folder, and returns {dir: that folder,
// marked: Map<page, marked text>, titles: Map<id, title>, requests: [{id,
// title, changelog, changed, added, removed}]}: the requests applied, in
// order, each with overlay()'s changes in this book, by their paths in it.
function overlaid (dir, overlays, messages) {
  const book = path.resolve(dir)
  const root = path.resolve(book, '..', '..', '..')
  if (path.relative(root, path.dirname(book)).split(path.sep).join('/') !== BOOKS) {
    throw new Error(`requests need a book in ${BOOKS}/, not ${dir}`)
  }
  let o = overlays.done.get(root)
  if (!o) {
    o = overlay(root, overlays.ids)
    overlays.done.set(root, o)
    messages.push(...o.left.map((l) => ({ level: 'warning', file: `${REQUESTS}/${l.req}`, line: 1, message: `left out of the requests applied: ${LEFT[l.reason](l.with)}` })))
  }
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'bookbuild-requests-'))
  overlays.temps.push(tmp)
  fs.cpSync(book, tmp, { recursive: true, filter: (src) => !src.endsWith('.md') || fs.statSync(src).isDirectory() })
  const prefix = `${path.basename(book)}/`
  const marked = new Map()
  for (const [p, text] of o.pages) {
    if (!p.startsWith(prefix)) continue
    write(tmp, p.slice(prefix.length), text)
    marked.set(p.slice(prefix.length), o.marked.get(p))
  }
  for (const [p, file] of o.files) if (p.startsWith(prefix)) write(tmp, p.slice(prefix.length), fs.readFileSync(file))
  const inBook = (list) => list.filter((p) => p.startsWith(prefix)).map((p) => p.slice(prefix.length))
  const requests = o.applied.map((id) => {
    const { title, changelog } = o.requests.get(id)
    const { changed, added, removed } = o.changes.get(id)
    return {
      id,
      title,
      changelog,
      changed: inBook(changed),
      added: inBook(added),
      removed: removed.filter((r) => r.page.startsWith(prefix)).map((r) => ({ ...r, page: r.page.slice(prefix.length) }))
    }
  })
  return { dir: tmp, marked, titles: new Map(o.applied.map((id) => [id, o.requests.get(id).title])), requests }
}

// Why overlay() left a request out.
const LEFT = {
  unknown: () => 'there is no such request',
  broken: () => 'its request.yml can\'t be read',
  errors: () => 'it has format errors',
  conflict: (ids) => `it is in conflict with ${ids.join(', ')}`,
  'not-after': (ids) => `it has anchors in the text of ${ids.join(', ')}, not in its after`,
  after: (ids) => `it is after ${ids.join(', ')}, left out`,
  cycle: () => 'its after goes round'
}

// plan works out what a version of a book publishes in a build: its pages,
// its nav and its start page (the first nav entry). The customer build drops
// team-only pages and areas, the nav headings they leave empty, and the
// Changes page; a team-only start page is a leak. A version built with
// requests applied gets the Requests page (requestsPage).
function plan (book, v, build, messages) {
  const c = v.catalog
  v.published = new Set([...c.pages.keys()].filter((p) => build === 'team' || (!isInternal(c, p) && p !== CHANGES)))
  v.files = new Set()
  v.rendered = new Map()
  const first = (items) => {
    for (const item of items) {
      const found = item.path ?? first(item.items)
      if (found) return found
    }
  }
  const start = first(c.nav.flatMap((group) => group.items)) ?? (c.pages.has('index.md') ? 'index.md' : [...c.pages.keys()][0])
  if (build === 'customer' && start && isInternal(c, start)) {
    const lines = c.pages.get(start).text.split('\n')
    const line = lines.findIndex((l) => /^internal:/.test(l)) + 1 || 1
    messages.push({ level: 'error', file: start, line, book: book.name, version: v.name, message: 'the book\'s start page is team-only' })
  }
  const keep = (items) => items.flatMap((item) => {
    if (item.path && !v.published.has(item.path)) return []
    const sub = keep(item.items)
    if (!item.path && !item.url && item.items.length && !sub.length) return []
    return [{ ...item, items: sub, internal: build === 'team' && !!item.path && isInternal(c, item.path) }]
  })
  v.nav = c.nav.map((group) => ({ items: keep(group.items) }))
  if (build === 'team' && c.pages.has(CHANGES)) {
    v.nav.unshift({ items: [{ title: c.pages.get(CHANGES).title ?? 'Changes', path: CHANGES, items: [] }] })
  }
  if (v.requests && requestsPage(book, v, build, messages)) {
    v.nav.unshift({ items: [{ title: 'Requests', path: REQUESTS_PAGE, items: [] }] })
  }
  v.start = start && v.published.has(start) ? start : first(v.nav.flatMap((group) => group.items))
}

// requestsPage puts the Requests page in a version built with requests applied
// (book-build.md, "Applying requests"): under each request applied, its
// changelog line, a link to each page of the version it changes or adds,
// and the name of each page of the book it removes. The customer build leaves
// out the team-only pages. It returns false, with an error, when the book has a page
// of its own at the Requests page's path.
function requestsPage (book, v, build, messages) {
  const c = v.catalog
  if (c.pages.has(REQUESTS_PAGE)) {
    messages.push({ level: 'error', file: REQUESTS_PAGE, line: 1, book: book.name, version: v.name, message: 'the Requests page goes here, in a build with requests applied: rename this page' })
    return false
  }
  const summary = 'The requests applied to this version, and the pages each one changes.'
  const lines = ['---', `summary: ${summary}`, '---', '# Requests', '', 'The requests applied to this version, in the order applied. Each link opens the page with the request\'s changes marked.']
  for (const r of v.requests) {
    const items = [
      ...r.changed.filter((p) => v.published.has(p)).map((p) => [p, `[](<${p}>)`]),
      ...r.added.filter((p) => v.published.has(p)).map((p) => [p, `[](<${p}>) (new)`]),
      ...r.removed.flatMap(({ page, text }) => {
        if (!isPage(c.book, page)) return []
        const { front, title } = readPage(text)
        if (build === 'customer' && isInternal({ book: c.book, pages: new Map([[page, { front }]]) }, page)) return []
        return [[page, `${md(title ?? page)} (removed)`]]
      })
    ].sort((x, y) => (x[0] < y[0] ? -1 : 1))
    lines.push('', `## ${md(r.id)}: ${md(r.title)}`, '', md(r.changelog), '')
    lines.push(...(items.length ? items.map(([, item]) => `* ${item}`) : ['It changes no page in this book.']))
  }
  c.pages.set(REQUESTS_PAGE, { text: lines.join('\n') + '\n', front: { summary }, id: 'requests', title: 'Requests' })
  v.published.add(REQUESTS_PAGE)
  return true
}

// md escapes text for Markdown, so a title shows as it is, on one line.
const md = (s) => String(s).replace(/\s+/g, ' ').trim().replace(/[\\`*_{}[\]()#+\-.!<>|:~&]/g, '\\$&')

// changesLinks reports a link from a page the customer build keeps to the
// Changes page, which it leaves out (links.js reports the team-only pages).
function changesLinks (c, p) {
  const tree = parsePage(c.pages.get(p).text)
  dropInternal(tree, 'customer')
  const found = []
  walk(tree, (node) => {
    if ((node.type !== 'link' && node.type !== 'definition') || external(node.url)) return
    const target = node.url.split('#')[0]
    if (target.endsWith('.md') && resolve(c, p, target) === CHANGES) {
      found.push({ level: 'error', file: p, line: node.position.start.line, message: `link to the Changes page, which the customer build leaves out: ${target}` })
    }
  })
  return found
}

// layoutContext is what a layout turns into a whole page (layouts/team.js).
function layoutContext ({ site, books, book, version, path: p, rendered, build }) {
  const up = '../'.repeat(p.split('/').length - 1)
  const root = `../../${up}`
  const rel = (to) => posix.relative(posix.dirname(p), html(to)) || posix.basename(html(to))
  const navItems = (items) => items.map((item) => ({
    title: item.title,
    href: item.path ? rel(item.path) : item.url,
    on: item.path === p,
    internal: item.internal,
    items: navItems(item.items)
  }))
  return {
    site,
    root,
    start: version.start ? rel(version.start) : `${root}index.html`,
    book: { name: book.name, title: book.title },
    version: { name: version.name, label: version.label, prerelease: version.prerelease },
    versions: book.versions.map((v) => {
      const missing = !v.published.has(p)
      const to = missing ? v.start : p
      return { name: v.name, label: v.label, on: v === version, missing, href: to ? `${root}${book.name}/${v.name}/${html(to)}` : `${root}${book.name}/${v.name}/index.html` }
    }),
    books: books.map((b) => ({
      name: b.name,
      title: b.title,
      on: b === book,
      versions: b.versions.filter((v) => v.start).map((v) => ({ label: v.label, on: v === version, href: `${root}${b.name}/${v.name}/${html(v.start)}` }))
    })),
    page: { path: p, title: rendered.title ?? p, html: rendered.html, internal: build === 'team' && isInternal(version.catalog, p) },
    nav: version.nav.map((group) => ({ items: navItems(group.items) }))
  }
}

// defaultVersion is the version a book opens on: Released, else its first.
const defaultVersion = (book) => book.versions.find((v) => v.name === 'released' && v.start) ?? book.versions.find((v) => v.start)

// html is a page's path in the site, relative to its version's folder.
const html = (p) => p.replace(/\.md$/, '.html')

function write (out, p, data) {
  const file = path.join(out, ...p.split('/'))
  fs.mkdirSync(path.dirname(file), { recursive: true })
  fs.writeFileSync(file, data)
}

// A start tag, with its attributes.
const TAG = /<([a-zA-Z][^\s/>]*)((?:\s+[^\s"'>/=]+(?:\s*=\s*(?:"[^"]*"|'[^']*'|[^\s"'=<>`]+))?)*)\s*\/?>/g
const ATTR = /([^\s"'>/=]+)(?:\s*=\s*("[^"]*"|'[^']*'|[^\s"'=<>`]+))?/g

// checkHtml returns an error, with its line, for each inline <script>, <style>
// element, style attribute, event-handler attribute, and javascript: URL (an
// inline script too) in a page's HTML, and
// (customer) each element with the class `internal`, which the customer build
// should have dropped.
export function checkHtml (text, { customer = false } = {}) {
  const found = []
  // Comments hide no tags: blank them out, keeping their lines.
  const source = text.replace(/<!--[\s\S]*?-->/g, (c) => c.replace(/[^\n]/g, ' '))
  const lineAt = (i) => source.slice(0, i).split('\n').length
  for (const m of source.matchAll(TAG)) {
    const tag = m[1].toLowerCase()
    const attrs = new Map([...m[2].matchAll(ATTR)].map((a) => [a[1].toLowerCase(), (a[2] ?? '').replace(/^["']|["']$/g, '')]))
    const error = (message) => found.push({ level: 'error', line: lineAt(m.index), message })
    if (tag === 'script' && !attrs.has('src')) error('an inline <script>: load scripts as files')
    if (tag === 'style') error('a <style> element: styles go in book.css')
    for (const [name] of attrs) {
      if (name === 'style') error(`a style attribute on <${tag}>: styles go in book.css`)
      else if (/^on/.test(name)) error(`an event-handler attribute, ${name}, on <${tag}>: scripts go in book.js`)
      else if (/^(href|src|action|formaction)$/.test(name) && /^[\x00-\x20]*javascript:/i.test(attrs.get(name).replace(/[\t\n\r]/g, ''))) {
        error(`a javascript: URL in ${name} on <${tag}>: scripts go in book.js`)
      }
    }
    if (customer && (attrs.get('class') ?? '').split(/\s+/).includes('internal')) {
      error(`team-only content published: <${tag} class="${attrs.get('class')}">`)
    }
  }
  return found
}

// pagefind indexes the site in out into out/pagefind/, with Pagefind
// (manual-books.md, "Search"), and returns its errors as messages.
async function pagefind (out) {
  const pf = await import('pagefind')
  try {
    const { index, errors } = await pf.createIndex({})
    const added = errors.length ? { errors: [] } : await index.addDirectory({ path: out })
    const done = errors.length || added.errors.length ? { errors: [] } : await index.writeFiles({ outputPath: path.join(out, 'pagefind') })
    return [...errors, ...added.errors, ...done.errors].map((e) => ({ level: 'error', file: 'pagefind/', line: 1, message: `Pagefind: ${e}` }))
  } finally {
    await pf.close()
  }
}
