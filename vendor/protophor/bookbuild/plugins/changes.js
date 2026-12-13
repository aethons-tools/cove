// changes.js: when options.compare has the page's text in the version it is
// compared with ({text}, text null for a page that is new), marks the change
// sites of goal's changes (manual-books.md, "Goal's changes") and returns
// them as render()'s `sites`: [{change, anchor, line, offset}]. The comparison
// is changes/compare.js's. Each site is a <div class="change-site"> with its
// anchor as its id, holding the links to its change and to its previous and
// next site, and the old text, or a link to the site that holds the text it
// replaces; the new text follows it in a <div class="change-new">. A
// difference with no mark is an error, or, with compare.unmarked 'show', the
// change Not marked.
//
// compare.book, compareBook()'s result for the whole book, gives the previous
// and next sites, and on the Changes page, the list of sites that ends each
// change's section and the section Not marked; without it, a site links to its
// change only. Without compare, blocks.js renders a `:::change` container as
// its content and drops a `::change` line.
import { posix } from 'node:path'
import remarkRehype from 'remark-rehype'
import { defListHastHandlers } from 'remark-definition-list'
import { unified } from 'unified'
import { error, parser, walk } from '../lib/tree.js'
import { CHANGES, UNMARKED, changesPage, comparePage } from '../changes/compare.js'
import requests from './requests.js'
import internal from './internal.js'
import links from './links.js'
import images from './images.js'
import blocks, { tableHtml } from './blocks.js'

export default function changes (context) {
  const { compare, catalog, path } = context
  if (!compare) return
  return (tree, file) => {
    const book = compare.book
    unmark(tree)
    const sections = book?.changes ?? (catalog.pages.has(CHANGES) ? changesPage(catalog.pages.get(CHANGES).text).sections : [])
    if (path === CHANGES) return listSites(tree, path, book)
    const r = comparePage(file.value, compare.text ?? null, { unmarked: book?.unmarked ?? compare.unmarked ?? 'error' })
    for (const m of r.messages) error(file, { line: m.line, column: 1 }, m.message)
    const old = r.sites.some((s) => s.old.length) ? oldBlocks(context, compare.text) : new Map()
    const children = []
    const sites = [...r.sites]
    let wrap // the change-new <div> taking the units of a site
    let until = -1 // the offset of its last unit
    for (const node of tree.children) {
      const at = node.position?.start.offset ?? -1
      while (sites.length && at >= sites[0].offset) {
        const s = sites.shift()
        // A box ends the new text before it: what follows is after the box.
        wrap = undefined
        children.push(box(s, path, sections, book, old))
        if (s.inserted.length) {
          wrap = { type: 'changeNew', data: { hName: 'div', hProperties: { className: ['change-new'] } }, children: [] }
          until = s.inserted.at(-1).node.position.start.offset
          children.push(wrap)
        }
      }
      if (wrap && at >= 0 && at <= until) {
        wrap.children.push(node)
        continue
      }
      children.push(node)
    }
    for (const s of sites) children.push(box(s, path, sections, book, old))
    tree.children = children
    file.data.sites = r.sites.map((s) => ({ change: s.change, anchor: s.anchor, line: s.line, offset: s.offset }))
  }
}

// unmark renders the change containers at the top of tree as their content,
// and drops the change lines there.
function unmark (tree) {
  tree.children = tree.children.flatMap(function flat (node) {
    if (node.type === 'containerDirective' && node.name === 'change') return node.children.flatMap(flat)
    if (node.type === 'leafDirective' && node.name === 'change') return []
    return [node]
  })
}

// oldBlocks renders the compared version's page as render() does, without
// the changes and diagrams, and returns its top-level blocks' HTML (hast) by
// their source offsets.
function oldBlocks (context, text) {
  const ctx = { ...context, compare: undefined }
  const processor = parser().use(requests, ctx).use(internal, ctx).use(links, ctx).use(images, ctx).use(blocks, ctx)
  const file = { path: context.path, value: text }
  const tree = processor.runSync(processor.parse(file), file)
  const toHast = unified().use(remarkRehype, { handlers: defListHastHandlers, allowDangerousHtml: true }).use(tableHtml)
  const out = new Map()
  for (const node of tree.children) {
    if (node.type === 'yaml' || !node.position) continue
    const hast = toHast.runSync({ type: 'root', children: [node] }, { ...file })
    walk(hast, (n) => { delete n.position })
    out.set(node.position.start.offset, hast.children)
  }
  return out
}

// box is a change site's <div>: the links to its change and to its previous
// and next site, and the old text.
function box (site, path, sections, book, old) {
  const section = sections.find((s) => s.id === site.change) ??
    (site.change === UNMARKED ? { id: UNMARKED, title: 'Not marked', slug: 'not-marked' } : undefined)
  const changes = href(path, CHANGES)
  const nav = [el('a', { className: ['change-name'], href: section ? `${changes}#${section.slug}` : changes }, [txt(section?.title ?? site.change)])]
  const found = book?.sites.find((s) => s.file === path && s.anchor === site.anchor)
  if (found) {
    const list = book.sites.filter((s) => s.change === site.change)
    const prev = list[found.n - 2]
    const next = list[found.n]
    nav.push(el('span', { className: ['change-count'] }, [txt(`${found.n} of ${found.of}`)]))
    nav.push(prev ? el('a', { className: ['change-prev'], href: `${href(path, prev.file)}#${prev.anchor}` }, [txt('‹ Previous')]) : el('span', { className: ['change-prev'] }, []))
    nav.push(next ? el('a', { className: ['change-next'], href: `${href(path, next.file)}#${next.anchor}` }, [txt('Next ›')]) : el('span', { className: ['change-next'] }, []))
  }
  let k = 0
  const oldText = site.old.flatMap((u) => old.get(u.node.position.start.offset) ?? [])
  // An old heading, in a container too, keeps out of the page's slugs: an id
  // of its own.
  for (const n of oldText) {
    walk(n, (h) => {
      if (/^h[1-6]$/.test(h.tagName)) h.properties = { ...h.properties, id: `${site.anchor}-old-${++k}` }
    })
  }
  const label = el('div', { className: ['change-label'] }, [txt('Old')])
  let what
  if (site.old.length) what = el('div', { className: ['change-old'] }, [label, ...oldText])
  else if (site.oldWith) {
    const holder = sections.find((s) => s.id === site.oldWith.change)?.title ?? (site.oldWith.change === UNMARKED ? 'Not marked' : site.oldWith.change)
    what = el('div', { className: ['change-old', 'change-none'] }, [label, el('p', {}, [txt('The text it replaces is under '),
      el('a', { href: `#${site.oldWith.anchor}` }, [txt(holder)]), txt('.')])])
  } else what = el('div', { className: ['change-old', 'change-none'] }, [label, el('p', {}, [txt(site.newPage ? 'This page is new.' : 'Nothing: the text below is new.')])])
  const children = [el('div', { className: ['change-nav'] }, nav), what]
  if (!site.inserted.length && !site.newPage) {
    children.push(el('p', { className: ['change-gone'] }, [txt(site.replaced ? 'Removed or replaced here: the new text around it is another change\'s.' : 'Removed here; nothing replaces it.')]))
  }
  return { type: 'changeSite', data: { hName: 'div', hProperties: { className: ['change-site'], id: site.anchor }, hChildren: children } }
}

// listSites ends each change's section of the Changes page with the list of
// its sites and removed pages, and adds the section Not marked when the book
// has one.
function listSites (tree, path, book) {
  if (!book) return
  const sections = book.changes.filter((c) => c.id !== UNMARKED)
  const children = []
  let open // the section being copied
  const close = () => {
    if (open) children.push(list(open))
    open = undefined
  }
  for (const node of tree.children) {
    if (node.type === 'heading' && node.depth <= 2) {
      close()
      if (node.depth === 2) open = sections.find((s) => s.line === node.position.start.line)
    }
    children.push(node)
  }
  close()
  const unmarked = book.changes.find((c) => c.id === UNMARKED)
  if (unmarked) {
    children.push({ type: 'heading', depth: 2, data: { hProperties: { id: unmarked.slug } }, children: [{ type: 'text', value: unmarked.title }] })
    children.push({ type: 'paragraph', children: [{ type: 'text', value: 'Differences with no change mark yet: goal may be behind main until the next merge.' }] })
    children.push(list(unmarked))
  }
  tree.children = children

  function list (change) {
    const items = [
      ...change.sites.map((s) => el('li', {}, [el('a', { href: `${href(path, s.file)}#${s.anchor}` }, [txt(s.title)]), txt(` (${s.n})`)])),
      ...change.removed.map((p) => el('li', {}, [txt('Removed page: '), el('code', {}, [txt(p)])]))
    ]
    return { type: 'changeSites', data: { hName: 'ul', hProperties: { className: ['change-sites'] }, hChildren: items } }
  }
}

// href is the URL of page `to` from page `from`.
function href (from, to) {
  const html = to.replace(/\.md$/, '.html')
  return posix.relative(posix.dirname(from), html) || posix.basename(html)
}

const el = (tagName, properties, children) => ({ type: 'element', tagName, properties, children })
const txt = (value) => ({ type: 'text', value })
