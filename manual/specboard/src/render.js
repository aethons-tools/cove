// Render: a page's AsciiDoc to the HTML of its article, as the team site
// renders it: Antora's asciidoc-loader against the worktree's catalog (so
// xrefs, images and includes resolve as in the build, and an xref that names
// no page gets the class `unresolved`), with the books' extensions from
// standards/extensions/ and the team site's attributes.
import { createRequire } from 'node:module'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'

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
// resolves cacheDir from. What it logs through Antora's logger goes to the
// console, prefixed with the logger's name. missingBrowser is its
// missing_browser: with note, a block with no headless Chrome to draw it shows
// its source with a note; kitBrowser stands in for the kit's Chrome (the
// tests' missing one).
export function diagrams ({ playbookDir, cacheDir, mmdc, missingBrowser, kitBrowser, env = process.env }) {
  const on = {}
  const context = {
    once: (event, fn) => { on[event] = fn },
    getLogger: (name) => Object.fromEntries(['error', 'warn', 'info', 'debug']
      .map((level) => [level, (...args) => console[level](`${name}:`, ...args)])),
  }
  standard('diagrams.js').register.call(context, {
    config: { cacheDir, ...(mmdc && { mmdc }), ...(missingBrowser && { missingBrowser }), ...(kitBrowser && { kitBrowser }) },
    playbook: { dir: playbookDir, env },
  })
  const siteAsciiDocConfig = {}
  on.beforeProcess({ siteAsciiDocConfig })
  return siteAsciiDocConfig.extensions[0]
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
