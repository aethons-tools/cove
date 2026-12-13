// Render: a page to the HTML of its article, as the books' site renders it:
// the book build's render() (manual/bookbuild/, book-build.md), the function
// and plugins the site uses, on a catalog with the request applied and
// marked (catalog.js).
import { existsSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const HERE = dirname(fileURLToPath(import.meta.url))
// BOOKBUILD is the book build's folder: manual/bookbuild/ in the repository,
// lib/bookbuild/ beside lib/specboard/ in the spec-board skill. Its packages
// are the books' (manual/node_modules), not the server's.
export const BOOKBUILD = [join(HERE, '..', '..', 'bookbuild'), join(HERE, '..', '..', '..', 'bookbuild')]
  .find((d) => existsSync(join(d, 'index.js'))) ?? join(HERE, '..', '..', 'bookbuild')
let bookbuildModule = null
// bookbuild is the book build's module interface: {catalog, render}, and
// the request tooling's overlay (requests/overlay.js), its writer, edit
// (requests/edit.js), and its model, requests (requests/model.js). A failed import stays
// failed until the whiteboard restarts: Node keeps a module that failed to
// load, so importing it again fails the same way even once the cause is
// fixed (npm ci in manual/, say).
export const bookbuild = () => (bookbuildModule ??= Promise.all([
  import(pathToFileURL(join(BOOKBUILD, 'index.js')).href),
  import(pathToFileURL(join(BOOKBUILD, 'requests', 'overlay.js')).href),
  import(pathToFileURL(join(BOOKBUILD, 'requests', 'edit.js')).href),
  import(pathToFileURL(join(BOOKBUILD, 'requests', 'model.js')).href),
]).then(([index, { overlay }, edit, requests]) => ({ ...index, overlay, edit, requests })))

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

export const unescapeAttr = (v) => v.replace(/&#x([0-9a-f]+);/gi, (_, h) => String.fromCodePoint(parseInt(h, 16))).replace(/&amp;/g, '&').replace(/&quot;/g, '"')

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

// markdownUrl is a Markdown page's URL in the preview's site: under its
// book's name and the version, as the site build publishes it.
export const markdownUrl = (name, version, path) => `/${name}/${version}/${path.replace(/\.md$/, '.html')}`

// renderMarkdown renders the page at path (its path in the book) of a book
// build catalog, whose pages hold the text to render: with the request
// applied and marked (catalog.js), its markers rendered with overlay
// ({titles}, the requests' titles by id), each block and text with its
// place (the book build's places: page.places, else the page's own text).
// With diagrams (the diagrams
// plugin's options: cache_dir, mmdc), its `mermaid` fences render through the
// plugin, a missing headless Chrome showing the source with a note; without,
// they show as drafts. It returns the page's
// title, its HTML (with its links that name no page or section marked
// `unresolved`), how many such links (unresolved) and the book build's
// messages.
export async function renderMarkdown (catalog, path, { diagrams = false, overlay = null } = {}) {
  const page = catalog.pages.get(path)
  if (!page) throw Object.assign(new Error(`${path} is not a page of the book`), { code: 'NOPAGE' })
  const shown = diagrams ? catalog : { ...catalog, pages: new Map(catalog.pages).set(path, { ...page, text: draftMermaid(page.text) }) }
  const out = await (await bookbuild()).render(shown, path, {
    build: 'team',
    places: true,
    ...(overlay && { overlay }),
    ...(diagrams && { diagrams: { ...diagrams, missing_browser: 'note' } }),
  })
  const { html, count } = markBroken(out.html, out.messages)
  return { title: out.title ?? null, html, unresolved: count, messages: out.messages }
}
