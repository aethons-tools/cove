// Catalog: the books' catalogs for a request's worktree, with the request
// and the requests in its `after` applied (manual-specboard.md, "The
// rendered page"). overlay(root, [id]) (the request tooling's
// requests/overlay.js) applies them in memory; each book in metafore/books/
// (a folder with a book.yml) is then written, applied, to a folder of its
// own under .specboard/tmp/ (its other files linked, not copied) for the book
// build's catalog() to read, as the site build does with requests
// (manual/bookbuild/site.js), and each page's text is set to its marked text,
// so it renders with the request's changes marked. Links and images, the
// request's new ones included, resolve as the build with the request applied
// resolves them. Each page has its places too (overlay's places option), so
// it renders with each block and text saying where its text comes from.
//
// sync() reads it all again; watch() runs sync when a file in the
// worktree's metafore/ changes: a page, a slot, an image or an attachment.
import { cpSync, existsSync, linkSync, mkdirSync, mkdtempSync, readdirSync, rmSync, watch as fsWatch, writeFileSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import { dirname, join } from 'node:path'
import { parse } from 'yaml'
import { BOOKS, CHECK_DIR, REQUESTS } from './config.js'
import { bookbuild, markdownUrl } from './render.js'

// bookError is what keeps a book from loading, for the tree and the
// preview: its catalog() failing on the book, a book.yml that doesn't parse
// or whose nav, exclude or internal_areas is not a list named so.
const bookError = (book, err) => `${err.name === 'YAMLParseError' || err.bookYml ? `${book}/book.yml` : book}: ${err.message}`

// linkTree puts the files under src, but its pages, in dest: hard links,
// so a big image costs nothing, or copies where a link can't go.
function linkTree (src, dest) {
  for (const e of readdirSync(src, { withFileTypes: true })) {
    const from = join(src, e.name)
    const to = join(dest, e.name)
    if (e.isDirectory()) {
      mkdirSync(to, { recursive: true })
      linkTree(from, to)
    } else if (e.isFile() && !e.name.endsWith('.md')) {
      try {
        linkSync(from, to)
      } catch {
        cpSync(from, to)
      }
    }
  }
}

function put (dir, path, data) {
  const file = join(dir, ...path.split('/'))
  mkdirSync(dirname(file), { recursive: true })
  writeFileSync(file, data)
}

// Catalog is one request's catalog. wt is its worktree and id the request;
// tmp is the folder for the books written applied; log takes what keeps a
// book from loading; load loads the book build and overlay (a test's stands
// in for it).
export class Catalog {
  constructor (wt, id, { tmp, log = () => {}, load = bookbuild } = {}) {
    this.wt = wt
    this.id = id
    this.tmp = tmp
    this.log = log
    this.loadBookbuild = load
    this.unavailable = null // why the book build did not load, or null
    this.unapplied = null // why the last sync could not apply the request, or null
    this.books = new Map() // book folder name → {catalog, dir} or {error}
    this.errors = new Map() // book → the error last logged
    // The request as overlay() applied it: changed, added and removed pages
    // (paths under metafore/books/), why it was left out (null when it
    // wasn't: {reason, with}), and the titles of the requests applied.
    this.changes = { changed: [], added: [], removed: [] }
    this.left = null
    this.titles = new Map()
    // The requests as the request tooling read them (model's), and, for each
    // page a request applied adds, that request's id.
    this.requests = new Map()
    this.added = new Map()
    this.generation = 0
    this.watcher = null
    this.timer = null
    this.pending = null
    this.dirs = []
  }

  async load () {
    await this.sync()
    return this
  }

  // sync reads the books again with the request applied. Syncs run one at a
  // time; settled() waits for the last one.
  sync () {
    this.pending = (this.pending || Promise.resolve()).catch(() => {}).then(() => this.#sync())
    return this.pending
  }

  async settled () {
    await this.pending?.catch(() => {})
  }

  async #sync () {
    let bb
    try {
      bb = await this.loadBookbuild()
    } catch (err) {
      if (this.unavailable !== err.message) this.log(`specboard: the book build did not load, so pages don't render until the whiteboard restarts: ${err.message}`)
      this.unavailable = err.message
      return
    }
    this.unavailable = null
    let o
    try {
      o = bb.overlay(this.wt, [this.id], { places: true })
    } catch (err) {
      // The next sync tries again: no restart needed.
      if (this.unapplied !== err.message) this.log(`specboard: applying ${this.id}: ${err.message}`)
      this.unapplied = err.message
      return
    }
    this.unapplied = null
    const left = o.left.find((l) => l.req === this.id)
    this.left = left ? { reason: left.reason, with: left.with ?? [] } : null
    this.changes = o.changes.get(this.id) ?? { changed: [], added: [], removed: [] }
    this.titles = new Map(o.applied.map((id) => [id, o.requests.get(id).title]))
    this.requests = o.requests
    this.added = new Map(o.applied.flatMap((id) => o.changes.get(id).added.map((p) => [p, id])))
    const root = join(this.wt, BOOKS)
    const names = existsSync(root) ? readdirSync(root, { withFileTypes: true }).filter((e) => e.isDirectory() && existsSync(join(root, e.name, 'book.yml'))).map((e) => e.name).sort() : []
    const books = new Map()
    const dirs = []
    for (const book of names) {
      const prefix = `${book}/`
      try {
        // The tree can't take a nav that is not a list of paths, which the
        // book build takes as is, nor can the book build an exclude or
        // internal_areas that is not a list.
        const yml = parse(await readFile(join(root, book, 'book.yml'), 'utf8'))
        if (yml?.nav != null && !(Array.isArray(yml.nav) && yml.nav.every((n) => typeof n === 'string'))) {
          throw Object.assign(new Error('nav: a list of nav files'), { bookYml: true })
        }
        for (const field of ['exclude', 'internal_areas']) {
          if (yml?.[field] != null && !Array.isArray(yml[field])) throw Object.assign(new Error(`${field}: a list of folders`), { bookYml: true })
        }
        mkdirSync(this.tmp, { recursive: true })
        const dir = mkdtempSync(join(this.tmp, `${this.id}-${book}-`))
        dirs.push(dir)
        linkTree(join(root, book), dir)
        for (const [p, text] of o.pages) if (p.startsWith(prefix)) put(dir, p.slice(prefix.length), text)
        for (const [p, file] of o.files) {
          if (!p.startsWith(prefix)) continue
          rmSync(join(dir, ...p.slice(prefix.length).split('/')), { force: true })
          mkdirSync(dirname(join(dir, ...p.slice(prefix.length).split('/'))), { recursive: true })
          cpSync(file, join(dir, ...p.slice(prefix.length).split('/')))
        }
        const catalog = bb.catalog(dir)
        // The catalog reads the text applied; the pages render the text marked.
        for (const [p, page] of catalog.pages) {
          if (!o.marked.has(prefix + p)) continue
          page.text = o.marked.get(prefix + p)
          page.places = o.places.get(prefix + p)
        }
        // The diagrams a render added stay, so the page needn't draw them again.
        const was = this.books.get(book)?.catalog
        if (was) for (const [k, f] of was.files) if (/(^|\/)_diagrams\//.test(k) && !catalog.files.has(k)) catalog.files.set(k, f)
        books.set(book, { catalog, dir })
        this.errors.delete(book)
      } catch (err) {
        const error = bookError(book, err)
        if (this.errors.get(book) !== error) this.log(`specboard: the book ${book}: ${error}`)
        this.errors.set(book, error)
        books.set(book, { error })
      }
    }
    this.books = books
    const old = this.dirs
    this.dirs = dirs
    for (const d of old) rmSync(d, { recursive: true, force: true })
    this.generation++
  }

  // state is a book's catalog as the last sync read it, {catalog}, or why
  // there is none, {error}.
  state (book) {
    if (this.unavailable) return { error: `the book build did not load (fix it, then restart the whiteboard): ${this.unavailable}` }
    if (this.unapplied) return { error: `applying ${this.id}: ${this.unapplied}` }
    const b = this.books.get(book)
    if (!b) return { error: `${book}: not a book` }
    return b.error ? { error: b.error } : { catalog: b.catalog }
  }

  // bookOf is the book a page (its path under metafore/books/) is in, and
  // its path in the book: {book, path}, or null.
  bookOf (page) {
    const at = page.indexOf('/')
    if (at < 0 || !this.books.has(page.slice(0, at))) return null
    return { book: page.slice(0, at), path: page.slice(at + 1) }
  }

  // page is a page by its path under metafore/books/: {book, path, catalog,
  // dir, url}, or null.
  page (page) {
    const b = this.bookOf(page)
    const entry = b && this.books.get(b.book)
    if (!entry?.catalog?.pages.has(b.path)) return null
    return { ...b, catalog: entry.catalog, dir: entry.dir, url: markdownUrl(entry.catalog.book.name, this.id, b.path) }
  }

  // source is the file a page's own text (its places' `p`) is in, under the
  // worktree: the page in the books, or in the directory of the request that
  // adds it.
  source (page) {
    const req = this.added.get(page)
    return req ? `${REQUESTS}/${req}/${page}` : `${BOOKS}/${page}`
  }

  // error is why the book a page is in did not load, or null.
  error (page) {
    const b = this.bookOf(page)
    return b ? this.books.get(b.book)?.error ?? null : null
  }

  // at is what a site URL names: {page} (its path under metafore/books/) or
  // {file, path} (a catalog file and its path under metafore/books/), or null.
  at (url) {
    for (const [book, { catalog }] of this.books) {
      if (!catalog) continue
      const prefix = `/${catalog.book.name}/${this.id}/`
      if (!url.startsWith(prefix)) continue
      let rest = url.slice(prefix.length)
      try { rest = decodeURI(rest) } catch {}
      const page = rest.replace(/\.html$/, '.md')
      if (rest.endsWith('.html') && catalog.pages.has(page)) return { page: `${book}/${page}` }
      if (catalog.files.has(rest)) return { file: catalog.files.get(rest), path: `${book}/${rest}` }
    }
    return null
  }

  // watch runs sync when a file under the worktree's metafore/ changes,
  // but in Check's folder for Vale, then calls onChange.
  watch (onChange = () => {}) {
    const dir = join(this.wt, 'metafore')
    if (!existsSync(dir)) return
    this.watcher = fsWatch(dir, { recursive: true }, (event, file) => {
      // Check's folder for Vale is no page: the books skip it.
      if (file && String(file).includes(CHECK_DIR)) return
      clearTimeout(this.timer)
      this.timer = setTimeout(() => {
        if (!existsSync(this.wt)) return
        this.sync().then(() => onChange(), () => {})
      }, 300)
    })
    this.watcher.on('error', () => {})
  }

  close () {
    clearTimeout(this.timer)
    this.watcher?.close()
    this.watcher = null
    this.settled().then(() => {
      for (const d of this.dirs) rmSync(d, { recursive: true, force: true })
      this.dirs = []
    })
  }
}
