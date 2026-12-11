// links.js: resolves each link to a page of the book (markdown-books.adoc, "The
// Markdown"). A relative link to a `.md` file must name a page in the catalog,
// and its `#slug` a section of that page in this build; `#slug` alone, a
// section of this page. The link then points at the page's HTML, and a link
// with no text shows the page's title. In the customer build, a link to a
// team-only page is a leak. A `.md` link out of the book (or into a folder
// book.yml excludes) is left as it is, with a warning. Other links are
// images.js's (files) or not the book's (URLs).
import { posix } from 'node:path'
import { error, headings, isInternal, outline, walk, warning } from '../lib/tree.js'

// external says whether url is not relative to the page: a scheme, `//host`,
// or `/path`.
export const external = (url) => /^([a-z][a-z0-9+.-]*:|\/)/i.test(url)

// resolve returns the book path that relative path p from page names, or
// undefined when it leaves the book or enters an excluded folder.
export function resolve (catalog, page, p) {
  let decoded = p
  try { decoded = decodeURI(p) } catch {}
  const target = posix.normalize(posix.join(posix.dirname(page), decoded))
  if (target.startsWith('../') || target === '..') return
  if ((catalog.book.exclude ?? []).some((ex) => target.startsWith(`${ex.replace(/\/+$/, '')}/`))) return
  return target
}

export default function links ({ catalog, path, build }) {
  return (tree, file) => {
    let own
    const titles = new Map() // a definition's identifier: its page's title
    walk(tree, (node) => {
      if ((node.type !== 'link' && node.type !== 'definition') || external(node.url)) return
      const hash = node.url.indexOf('#')
      const p = hash < 0 ? node.url : node.url.slice(0, hash)
      const slug = hash < 0 ? '' : node.url.slice(hash + 1)
      if (p === '') {
        own ??= headings(tree).slugs
        if (slug && !own.has(slug)) error(file, node, `link to a section that isn't there: #${slug}`)
        node.data = { ...node.data, linked: true }
        return
      }
      if (!p.endsWith('.md')) return
      node.data = { ...node.data, linked: true }
      const target = resolve(catalog, path, p)
      if (target === undefined) return warning(file, node, `link out of the book: ${p}`)
      const found = outline(catalog, target, build)
      if (!found) return error(file, node, `link to a page that isn't there: ${p}`)
      if (build === 'customer' && isInternal(catalog, target)) error(file, node, `link to a team-only page: ${p}`)
      else if (slug && !found.slugs.has(slug)) error(file, node, `link to a section that isn't there: ${p}#${slug}`)
      node.url = p.replace(/\.md$/, '.html') + (hash < 0 ? '' : node.url.slice(hash))
      const title = found.title ?? target
      if (node.type === 'definition') titles.set(node.identifier, title)
      else if (node.children.length === 0) node.children = [{ type: 'text', value: title }]
    })
    walk(tree, (node) => {
      if (node.type === 'linkReference' && node.children.length === 0 && titles.has(node.identifier)) {
        node.children = [{ type: 'text', value: titles.get(node.identifier) }]
      }
    })
  }
}
