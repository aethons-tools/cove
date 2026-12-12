// Render: a page to the HTML of its article, as the team site renders it.
// An AsciiDoc page: Antora's asciidoc-loader against the worktree's catalog
// (so xrefs, images and includes resolve as in the build, and an xref that
// names no page gets the class `unresolved`), with the books' extensions from
// standards/extensions/ and the team site's attributes. A Markdown page: the
// book build's render() (manual/bookbuild/, book-build.adoc), the function
// and plugins the site uses.
import { existsSync } from 'node:fs'
import { createRequire } from 'node:module'
import { dirname, join } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const require = createRequire(import.meta.url)
const loadAsciiDoc = require('@antora/asciidoc-loader')
// The loader logs each unresolved xref; the preview shows them instead.
require(createRequire(require.resolve('@antora/asciidoc-loader')).resolve('@antora/logger')).configure({ level: 'silent' })

export const STANDARDS = join(dirname(fileURLToPath(import.meta.url)), '..', '..', '..', 'standards', 'extensions')
// Required when first used, after bin/specboard.js has set the current
// directory internal-blocks.js finds @asciidoctor/core from.
export const standard = (name) => require(join(STANDARDS, name))

// draftDiagrams stands in for diagrams.js while someone types: a Mermaid
// block shows as its source, marked to render after a pause.
export const draftDiagrams = {
  register (registry) {
    registry.block('mermaid', function () {
      this.onContext('listing')
      this.parseContentAs('raw')
      this.process((parent, reader, attrs) => {
        const opts = { role: 'specboard-diagram' }
        if (attrs.id) opts.id = attrs.id
        const block = this.createBlock(parent, 'listing', reader.getLines(), opts)
        if (attrs.title) block.setTitle(attrs.title)
        return block
      })
    })
  },
}

// sourceLines gives each block with a source line the role specboard-line-<n>,
// which the screen turns into data-line to scroll the preview with the editor.
export const sourceLines = {
  register (registry) {
    registry.treeProcessor(function () {
      this.process((doc) => {
        for (const node of doc.findBy((n) => n !== doc && n.getLineNumber?.())) {
          node.addRole(`specboard-line-${node.getLineNumber()}`)
        }
      })
    })
  },
}

// diagrams is diagrams.js's AsciiDoc extension, which renders each Mermaid
// block with mmdc into an SVG it adds to the catalog. It is an Antora
// extension, so this runs its register and beforeProcess as Antora would.
// playbookDir is where it looks for mmdc (the books' node_modules) and
// resolves cacheDir from. What it logs through Antora's logger goes through
// logger(). missingBrowser is its
// missing_browser: with note, a block with no headless Chrome to draw it shows
// its source with a note; kitBrowser stands in for the kit's Chrome (the
// tests' missing one).
export function diagrams ({ playbookDir, cacheDir, mmdc, missingBrowser, kitBrowser, env = process.env }) {
  const on = {}
  const context = {
    once: (event, fn) => { on[event] = fn },
    getLogger: logger,
  }
  standard('diagrams.js').register.call(context, {
    config: { cacheDir, ...(mmdc && { mmdc }), ...(missingBrowser && { missingBrowser }), ...(kitBrowser && { kitBrowser }) },
    playbook: { dir: playbookDir, env },
  })
  const siteAsciiDocConfig = {}
  on.beforeProcess({ siteAsciiDocConfig })
  return siteAsciiDocConfig.extensions[0]
}

// logger is the logger an Antora extension gets for name: an error or a
// warning goes to the console, prefixed with name; info and debug are
// dropped, as Antora's logger drops them at its default level, warn.
export function logger (name) {
  const drop = () => {}
  return {
    error: (...args) => console.error(`${name}:`, ...args),
    warn: (...args) => console.warn(`${name}:`, ...args),
    info: drop,
    debug: drop,
  }
}

// extensions are the AsciiDoc extensions a page renders with: diagrams (an
// extension from diagrams()) or, without, Mermaid blocks as drafts.
export function extensions ({ diagrams = null } = {}) {
  return [standard('internal-blocks.js'), diagrams || draftDiagrams, sourceLines]
}

// render renders the page at path (worktree-relative) of catalog with text
// as its source. With diagrams (an extension from diagrams()), Mermaid blocks
// render; without, they show as drafts. It returns the page's title and
// contents as HTML, and its site URL (the base of its relative links).
export function render (catalog, path, text, { diagrams = null } = {}) {
  const page = catalog.page(path)
  if (!page) throw Object.assign(new Error(`${path} is not a page of either book`), { code: 'NOPAGE' })
  const file = { path: page.path, dirname: page.dirname, src: page.src, pub: page.pub, contents: Buffer.from(text) }
  const { asciidoc } = catalog.books[page.book]
  const doc = loadAsciiDoc(file, catalog.catalog, {
    ...asciidoc,
    attributes: { ...asciidoc.attributes },
    extensions: extensions({ diagrams }),
    sourcemap: true,
  })
  return { title: doc.getDocumentTitle() ?? null, html: doc.convert(), url: page.pub.url }
}

// --- Markdown pages

const HERE = dirname(fileURLToPath(import.meta.url))
// BOOKBUILD is the book build's folder: manual/bookbuild/ in the repository,
// lib/bookbuild/ beside lib/specboard/ in the spec-board skill. Its packages
// are the books' (manual/node_modules), not the server's.
export const BOOKBUILD = [join(HERE, '..', '..', 'bookbuild'), join(HERE, '..', '..', '..', 'bookbuild')]
  .find((d) => existsSync(join(d, 'index.js'))) ?? join(HERE, '..', '..', 'bookbuild')
let bookbuildModule = null
// bookbuild is the book build's module interface: {catalog, render}. A
// failed import stays failed until the whiteboard restarts: Node keeps a
// module that failed to load, so importing it again fails the same way even
// once the cause is fixed (npm ci in manual/, say).
export const bookbuild = () => (bookbuildModule ??= import(pathToFileURL(join(BOOKBUILD, 'index.js')).href))

// A `mermaid` fence's opening line, and MERMAID whether a page has one.
const MERMAID_FENCE = /^( {0,3})(`{3,}|~{3,})([ \t]*)mermaid(?=\s|$)/gm
export const MERMAID = /^ {0,3}(`{3,}|~{3,})[ \t]*mermaid(\s|$)/m

// draftMermaid stands in for the diagrams plugin while someone types: each
// `mermaid` fence becomes a `diagram` fence, of the same length so every
// offset stays, which renders as its source (class language-diagram).
export const draftMermaid = (text) => text.replace(MERMAID_FENCE, '$1$2$3diagram')

// The book build's messages for a link that names no page or section.
const BROKEN = /^link to a (page|section) that isn't there: (.+)$/

// brokenHref says whether an href, as the book build wrote it, is one of the
// links its messages report: a link to a missing page keeps its .md path; one
// to a missing section has its page's .html path and the #slug.
function brokenHref (messages) {
  const hrefs = new Set()
  const pages = []
  for (const m of messages) {
    const b = BROKEN.exec(m.message)
    if (!b) continue
    if (b[1] === 'page') {
      pages.push(b[2])
    } else {
      const at = b[2].indexOf('#')
      hrefs.add(b[2].slice(0, at).replace(/\.md$/, '.html') + b[2].slice(at))
    }
  }
  return (href) => hrefs.has(href) || pages.some((p) => href === p || href.startsWith(p + '#'))
}

const unescapeAttr = (v) => v.replace(/&#x([0-9a-f]+);/gi, (_, h) => String.fromCodePoint(parseInt(h, 16))).replace(/&amp;/g, '&').replace(/&quot;/g, '"')

// markBroken adds the class `unresolved` to each link in html that messages
// report, and counts them.
export function markBroken (html, messages) {
  const broken = brokenHref(messages)
  let count = 0
  const out = html.replace(/<a ([^>]*)>/g, (tag, attrs) => {
    const href = /(?:^|\s)href="([^"]*)"/.exec(attrs)?.[1]
    if (href === undefined || !broken(unescapeAttr(href))) return tag
    count++
    return /(?:^|\s)class="/.test(attrs)
      ? `<a ${attrs.replace(/((?:^|\s)class=")/, '$1unresolved ')}>`
      : `<a ${attrs} class="unresolved">`
  })
  return { html: out, count }
}

// lineNumbers adds to each element with a source offset (data-o, the book
// build's offsets) the line of text it is on, as data-line, for scrolling
// the preview with the editor.
export function lineNumbers (html, text) {
  const starts = [0]
  for (let i = text.indexOf('\n'); i >= 0; i = text.indexOf('\n', i + 1)) starts.push(i + 1)
  const lineAt = (o) => {
    let lo = 0
    let hi = starts.length - 1
    while (lo < hi) {
      const mid = (lo + hi + 1) >> 1
      if (starts[mid] <= o) lo = mid
      else hi = mid - 1
    }
    return lo + 1
  }
  return html.replace(/ data-o="(\d+)"/g, (attr, o) => `${attr} data-line="${lineAt(Number(o))}"`)
}

// markdownUrl is a Markdown page's URL in the preview's site: under its
// book's name and the version, as the site build publishes it.
export const markdownUrl = (name, version, path) => `/${name}/${version}/${path.replace(/\.md$/, '.html')}`

// renderMarkdown renders the page at path (its path in the book) of a book
// build catalog, whose pages hold the text to render. With diagrams, its
// `mermaid` fences render through the diagrams plugin, a missing headless
// Chrome showing the source with a note; without, they show as drafts. It
// returns the page's title, its HTML (with its links that name no page or
// section marked `unresolved`, and source lines), how many such links
// (unresolved) and the book build's messages.
export async function renderMarkdown (catalog, path, { diagrams = false } = {}) {
  const page = catalog.pages.get(path)
  if (!page) throw Object.assign(new Error(`${path} is not a page of the book`), { code: 'NOPAGE' })
  const text = page.text
  const shown = diagrams ? catalog : { ...catalog, pages: new Map(catalog.pages).set(path, { ...page, text: draftMermaid(text) }) }
  const out = await (await bookbuild()).render(shown, path, {
    build: 'team',
    offsets: true,
    ...(diagrams && { diagrams: { missing_browser: 'note' } }),
  })
  const { html, count } = markBroken(lineNumbers(out.html, text), out.messages)
  return { title: out.title ?? null, html, unresolved: count, messages: out.messages }
}
