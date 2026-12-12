// Catalog: the books' catalogs for a topic's worktree. An AsciiDoc book's
// are in one Antora content catalog (pages, nav, images, attachments,
// partials and examples, and each book's AsciiDoc attributes), built with
// Antora's own ContentCatalog so xrefs, images and includes resolve as the
// books' build resolves them. A Markdown book's is the book build's catalog()
// (book-build.adoc, "The catalog"): its pages, nav, images and attachments.
// sync() brings both in step with the worktree's files; watch() runs sync
// when files come and go.
import { existsSync, readFileSync, statSync, watch as fsWatch } from 'node:fs'
import { readFile, readdir } from 'node:fs/promises'
import { createRequire } from 'node:module'
import { extname, join } from 'node:path'
import { parse } from 'yaml'
import { DEFAULTS } from './config.js'
import { bookbuild, markdownUrl } from './render.js'

const require = createRequire(import.meta.url)
const ContentCatalog = require('@antora/content-classifier/content-catalog')
const collateAsciiDocAttributes = require('@antora/asciidoc-loader/config/collate-asciidoc-attributes')
const asciidoctor = require('@asciidoctor/core')()

// The version a topic's pages publish under by default: a topic is a change
// to goal (manual/antora-playbook.yml maps the goal branch to it). A catalog
// uses specboard.yml's goal.
export const VERSION = DEFAULTS.goal
const FAMILIES = { pages: 'page', images: 'image', attachments: 'attachment', partials: 'partial', examples: 'example' }
const TITLE = /^=[ \t]+(\S.*)$/m

// pathsOf lists the files under dir, recursively, as paths relative to it.
async function pathsOf (dir, prefix = '') {
  let entries
  try {
    entries = await readdir(dir, { withFileTypes: true })
  } catch {
    return []
  }
  const out = []
  for (const e of entries) {
    if (e.isDirectory()) out.push(...await pathsOf(join(dir, e.name), prefix + e.name + '/'))
    else if (e.isFile()) out.push(prefix + e.name)
  }
  return out
}

// siteAttributes are the team site's AsciiDoc attributes, from the
// worktree's playbook (specboard.yml's playbook).
async function siteAttributes (wt, path) {
  try {
    const playbook = parse(await readFile(join(wt, path), 'utf8')) || {}
    return { ...playbook.asciidoc?.attributes }
  } catch {
    return {}
  }
}

// doctitle is a page's title as HTML, as the build gives it to an xref with
// no text.
function doctitle (text) {
  const line = TITLE.exec(text)?.[1]
  return line ? asciidoctor.load(`= ${line}`, { parse_header_only: true }).getDocumentTitle() : null
}

// bookFile is the catalog entry for a book file: src.file is its
// worktree-relative path, as the screen names a page.
function bookFile (wt, path, book, version, { component, module, family, relative }) {
  return {
    path: `modules/${module}/${family === 'nav' ? '' : `${family}s/`}${relative}`,
    src: { component, version, module, family, relative, abspath: join(wt, path), file: path },
    // A file under a directory or with a name starting with _ is private, as Antora has it.
    ...(('/' + relative).includes('/_') && { private: true }),
    book,
  }
}

// lazy makes a catalog file read its contents, and a page its title (the
// text of an xref with none), from disk when asked for, so the catalog has
// what is on disk without reading every page up front.
function lazy (file) {
  const abs = file.src.abspath
  let cache = null
  const read = () => {
    const mtime = statSync(abs, { throwIfNoEntry: false })?.mtimeMs
    if (!cache || cache.mtime !== mtime) cache = { mtime, contents: mtime === undefined ? Buffer.alloc(0) : readFileSync(abs) }
    return cache
  }
  Object.defineProperty(file, 'contents', { configurable: true, get: () => read().contents, set () {} })
  if (file.src.family === 'page') {
    Object.defineProperty(file, 'asciidoc', {
      configurable: true,
      get () {
        const c = read()
        if (c.title === undefined) c.title = doctitle(c.contents.toString())
        return c.title ? { doctitle: c.title, xreftext: c.title, navtitle: c.title } : undefined
      },
    })
  }
  return file
}

// markdownError is what keeps a Markdown book from loading, for the tree and
// the preview: its catalog() failing on the book, a book.yml that doesn't
// parse or whose nav is not a list named so.
const markdownError = (book, err) => `${err.name === 'YAMLParseError' || err.bookYml ? `${book}/book.yml` : book}: ${err.message}`

// Catalog is one worktree's catalog: `catalog` is the ContentCatalog, rebuilt
// in place by sync(). cfg is the topic's config: its books, playbook and goal
// (the version its pages are under). log takes what keeps a Markdown book
// from loading; load loads the book build (a test's stands in for it).
export class Catalog {
  constructor (wt, cfg = DEFAULTS, { log = () => {}, load = bookbuild } = {}) {
    this.wt = wt
    this.cfg = cfg
    this.log = log
    this.loadBookbuild = load
    this.unavailable = null // why the book build did not load, or null
    this.errors = new Map() // Markdown book dir → why its catalog did not load
    this.version = cfg.goal
    this.catalog = null
    this.books = {} // AsciiDoc book dir → { name, title, asciidoc }
    this.markdown = new Map() // Markdown book dir → its book build catalog (null until loaded)
    this.texts = new Map() // a Markdown page's absolute path → {mtime, text}
    this.listed = new Map() // Markdown book dir → its files when last read
    this.files = new Map() // worktree-relative path → catalog file
    this.watchers = []
    this.timer = null
    this.pending = null
  }

  // load registers the books and adds their files.
  async load () {
    this.catalog = new ContentCatalog({ urls: { htmlExtensionStyle: 'default' } })
    const attributes = await siteAttributes(this.wt, this.cfg.playbook)
    for (const book of this.cfg.books) {
      if (existsSync(join(this.wt, book, 'book.yml'))) {
        this.markdown.set(book, null)
        continue
      }
      let d
      try {
        d = parse(await readFile(join(this.wt, book, 'antora.yml'), 'utf8')) || {}
      } catch {
        continue
      }
      const asciidoc = {
        attributes: d.asciidoc?.attributes
          ? collateAsciiDocAttributes(d.asciidoc.attributes, { initial: { ...attributes }, merge: true })
          : attributes,
      }
      this.catalog.registerComponentVersion(d.name, this.version, { title: d.title, asciidoc })
      this.books[book] = { name: d.name, title: d.title, nav: d.nav || [], startPage: d.start_page, asciidoc }
    }
    await this.sync()
    for (const d of Object.values(this.books)) {
      this.catalog.registerComponentVersionStartPage(d.name, this.version, d.startPage)
    }
    return this
  }

  // sync adds the files on disk the catalog lacks and removes the ones gone
  // from disk; it returns how many it added and removed. With nav, it also
  // reads a Markdown book again whose book.yml or nav files changed (the
  // page tree). Syncs run one at a
  // time; settled() waits for the last one.
  sync (options = {}) {
    this.pending = (this.pending || Promise.resolve()).catch(() => {}).then(() => this.#sync(options))
    return this.pending
  }

  async settled () {
    await this.pending?.catch(() => {})
  }

  async #sync (options) {
    const md = await this.#syncMarkdown(options)
    const want = new Map()
    for (const [book, d] of Object.entries(this.books)) {
      for (const rel of await pathsOf(join(this.wt, book, 'modules'))) {
        const [module, familyDir, ...rest] = rel.split('/')
        let family = FAMILIES[familyDir]
        let relative = rest.join('/')
        if (rel.endsWith('/nav.adoc') && d.nav.includes(`modules/${rel}`)) {
          family = 'nav'
          relative = rel.slice(module.length + 1)
        } else if (!family || !rest.length || (family === 'page' && extname(relative) !== '.adoc')) {
          continue
        } else if (family === 'image' && !extname(relative)) {
          continue
        }
        want.set(`${book}/modules/${rel}`, { book, src: { component: d.name, module, family, relative } })
      }
    }
    let added = 0
    let removed = 0
    for (const [path, file] of this.files) {
      if (want.has(path)) continue
      this.catalog.removeFile(file)
      this.files.delete(path)
      removed++
    }
    for (const [path, { book, src }] of want) {
      if (this.files.has(path)) continue
      const file = lazy(this.catalog.addFile(bookFile(this.wt, path, book, this.version, src)))
      this.files.set(path, file)
      added++
    }
    return { added: added + md.added, removed: removed + md.removed }
  }

  // #syncMarkdown reads each Markdown book's catalog again when a file came
  // or went since it last did, or with nav, book.yml or a nav file changed
  // (a page saved in place changes nothing: the book build takes seconds on
  // a big book),
  // keeping the diagrams a render added to its files; a book that did not
  // load, at each sync, its error logged when it changes. It counts the pages
  // and files added and removed. When the book build does not load, the
  // Markdown books stay unloaded (logged once) and the AsciiDoc books go on;
  // the book build loads only once the whiteboard restarts (render.js).
  async #syncMarkdown ({ nav = false } = {}) {
    let added = 0
    let removed = 0
    if (!this.markdown.size) return { added, removed }
    let catalog
    try {
      ({ catalog } = await this.loadBookbuild())
    } catch (err) {
      if (this.unavailable !== err.message) this.log(`specboard: the book build did not load, so Markdown books don't render until the whiteboard restarts: ${err.message}`)
      this.unavailable = err.message
      return { added, removed }
    }
    this.unavailable = null
    for (const [book, was] of this.markdown) {
      const paths = (await pathsOf(join(this.wt, book))).sort().join('\0')
      // book.yml and the nav files, which the page tree shows.
      const navs = (c) => c ? ['book.yml', ...c.book.nav].map((n) => statSync(join(this.wt, book, n), { throwIfNoEntry: false })?.mtimeMs ?? '').join('\0') : ''
      const last = this.listed.get(book)
      if (was && last?.paths === paths && (!nav || last.navs === navs(was))) continue
      let now
      try {
        // The book build takes a nav that is not a list of paths as is, and
        // fails on it later or not at all; the tree can't take it.
        const nav = parse(await readFile(join(this.wt, book, 'book.yml'), 'utf8'))?.nav
        if (nav != null && !(Array.isArray(nav) && nav.every((n) => typeof n === 'string'))) {
          throw Object.assign(new Error('nav: a list of nav files'), { bookYml: true })
        }
        now = catalog(join(this.wt, book))
        this.errors.delete(book)
      } catch (err) {
        const error = markdownError(book, err)
        if (this.errors.get(book) !== error) this.log(`specboard: the Markdown book ${book}: ${error}`)
        this.errors.set(book, error)
        now = null
      }
      const keys = (c) => new Set(c ? [...c.pages.keys(), ...c.files.keys()] : [])
      const before = keys(was)
      const after = keys(now)
      for (const k of after) if (!before.has(k)) added++
      for (const k of before) if (!after.has(k) && !/(^|\/)_diagrams\//.test(k)) removed++
      if (now && was) for (const [k, f] of was.files) if (/(^|\/)_diagrams\//.test(k) && !now.files.has(k)) now.files.set(k, f)
      this.markdown.set(book, now)
      this.listed.set(book, { paths, navs: navs(now) })
    }
    return { added, removed }
  }

  // markdownDir is the Markdown book folder a worktree-relative file is in,
  // loaded or not, or null.
  markdownDir (file) {
    for (const book of this.markdown.keys()) if (file.startsWith(book + '/')) return book
    return null
  }

  // markdownError is why the Markdown book a worktree-relative file is in did
  // not load, or null.
  markdownError (file) {
    const book = this.markdownDir(file)
    return book ? this.errors.get(book) ?? null : null
  }

  // markdownState is a Markdown book's catalog as the last sync read it,
  // {catalog}, or why there is none, {error}.
  markdownState (book) {
    if (this.unavailable) return { error: `the book build did not load (fix it, then restart the whiteboard): ${this.unavailable}` }
    if (this.errors.has(book)) return { error: this.errors.get(book) }
    return this.markdown.get(book) ? { catalog: this.markdown.get(book) } : { error: `${book}: not a Markdown book` }
  }

  // markdownBook is the Markdown book a worktree-relative file is in:
  // {book, path (in the book), catalog}, or null.
  markdownBook (file) {
    for (const [book, catalog] of this.markdown) {
      if (catalog && file.startsWith(book + '/')) return { book, path: file.slice(book.length + 1), catalog }
    }
    return null
  }

  // markdownPage is a Markdown book's page, by its worktree-relative path:
  // {book, path, catalog, url}, or null.
  markdownPage (file) {
    const b = this.markdownBook(file)
    if (!b?.catalog.pages.has(b.path)) return null
    return { ...b, url: markdownUrl(b.catalog.book.name, this.version, b.path) }
  }

  // markdownView is the catalog a Markdown page renders against: the
  // book's, with the page's text as text and every other page's text read
  // from disk when a link asks for it, so a section added on another page
  // resolves at once. (Its title and front matter stay as the last sync read
  // them.)
  markdownView (file, text) {
    const { book, path, catalog } = this.markdownBook(file)
    const pages = new Map()
    for (const [p, page] of catalog.pages) {
      if (p === path) {
        pages.set(p, { ...page, text })
        continue
      }
      const abs = join(this.wt, book, p)
      const entry = { ...page }
      Object.defineProperty(entry, 'text', { enumerable: true, get: () => this.#textOf(abs, page.text) })
      pages.set(p, entry)
    }
    return { ...catalog, pages }
  }

  #textOf (abs, fallback) {
    const mtime = statSync(abs, { throwIfNoEntry: false })?.mtimeMs
    if (mtime === undefined) return fallback
    let c = this.texts.get(abs)
    if (!c || c.mtime !== mtime) this.texts.set(abs, (c = { mtime, text: readFileSync(abs, 'utf8') }))
    return c.text
  }

  // markdownAt is what a site URL names in a Markdown book: {page} (its
  // worktree-relative path) or {file, path} (a catalog file and its
  // worktree-relative path), or null.
  markdownAt (url) {
    for (const [book, catalog] of this.markdown) {
      if (!catalog) continue
      const prefix = `/${catalog.book.name}/${this.version}/`
      if (!url.startsWith(prefix)) continue
      let rest = url.slice(prefix.length)
      try { rest = decodeURI(rest) } catch {}
      const page = rest.replace(/\.html$/, '.md')
      if (rest.endsWith('.html') && catalog.pages.has(page)) return { page: `${book}/${page}` }
      if (catalog.files.has(rest)) return { file: catalog.files.get(rest), path: `${book}/${rest}` }
    }
    return null
  }

  // page is the catalog file of a page by its worktree-relative path.
  page (path) {
    const file = this.files.get(path)
    return file?.src.family === 'page' ? file : null
  }

  // byUrl is the published file (a page, an image, an attachment) at a site URL.
  byUrl (url) {
    return this.catalog.getFiles((f) => f.pub?.url === url && f.out)[0] || null
  }

  // watch runs sync when a file is added, removed or renamed under an
  // AsciiDoc book's modules or in a Markdown book, then calls onChange with
  // what changed.
  watch (onChange = () => {}) {
    const dirs = [...Object.keys(this.books).map((b) => join(b, 'modules')), ...this.markdown.keys()]
    for (const rel of dirs) {
      const dir = join(this.wt, rel)
      if (!existsSync(dir)) continue
      const w = fsWatch(dir, { recursive: true }, (event) => {
        if (event !== 'rename') return
        clearTimeout(this.timer)
        this.timer = setTimeout(() => {
          if (!existsSync(this.wt)) return
          this.sync().then((out) => { if (out.added || out.removed) onChange(out) }, () => {})
        }, 50)
      })
      w.on('error', () => {})
      this.watchers.push(w)
    }
  }

  close () {
    clearTimeout(this.timer)
    for (const w of this.watchers) w.close()
    this.watchers = []
  }
}
