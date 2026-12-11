// Helpers the book build's plugins share: walking a tree, a node's text, the
// parser, heading slugs, and reporting a message on a node.
import GithubSlugger from 'github-slugger'
import { unified } from 'unified'
import remarkParse from 'remark-parse'
import remarkGfm from 'remark-gfm'
import remarkFrontmatter from 'remark-frontmatter'
import remarkDirective from 'remark-directive'
import { remarkDefinitionList } from 'remark-definition-list'
import { dropInternal } from '../plugins/internal.js'

// parser parses a page as book-build.adoc's first step does.
export function parser () {
  return unified().use(remarkParse).use(remarkGfm).use(remarkFrontmatter, ['yaml'])
    .use(remarkDirective).use(remarkDefinitionList)
}

const parse = parser()

// parsePage returns a page's mdast.
export function parsePage (text) {
  return parse.parse(text)
}

// walk calls fn(node, index, parent) on every node under tree, parents first.
// fn returns SKIP not to enter the node, or, when it has replaced or removed
// nodes in parent.children, the index to go on at (without entering the node).
export const SKIP = Symbol('skip')
export function walk (tree, fn) {
  const go = (node, index, parent) => {
    const next = fn(node, index, parent)
    if (typeof next === 'number') return next
    if (next !== SKIP && node.children) {
      for (let i = 0; i < node.children.length;) i = go(node.children[i], i, node)
    }
    return index + 1
  }
  go(tree, 0, undefined)
}

// text returns a node's text as rehype-slug sees it once rendered: no image
// alt text and no raw HTML.
export function text (node) {
  if (node.type === 'text' || node.type === 'inlineCode') return node.value
  if (node.type === 'image' || node.type === 'html') return ''
  return (node.children ?? []).map(text).join('')
}

// headings returns the slugs of tree's headings (as rehype-slug makes them,
// GitHub's) and the text of its first level-1 heading.
export function headings (tree) {
  const slugger = new GithubSlugger()
  const slugs = new Set()
  let title
  walk(tree, (node) => {
    if (node.type !== 'heading') return
    const t = text(node)
    slugs.add(slugger.slug(t))
    if (node.depth === 1 && title === undefined) title = t.trim()
    return SKIP
  })
  return { slugs, title }
}

const outlines = new WeakMap()

// outline returns a catalog page's heading slugs and title in a build, with
// the build's team-only content dropped; undefined if there is no such page.
export function outline (catalog, path, build) {
  const page = catalog.pages.get(path)
  if (!page) return
  let cache = outlines.get(catalog)
  if (!cache) outlines.set(catalog, (cache = new Map()))
  const key = `${build}\0${path}`
  if (!cache.has(key)) {
    const tree = parsePage(page.text)
    dropInternal(tree, build)
    cache.set(key, headings(tree))
  }
  return cache.get(key)
}

// isInternal says whether a catalog page is team-only: `internal: true` in its
// front matter, or in an area that book.yml's internal_areas lists.
export function isInternal (catalog, path) {
  if (catalog.pages.get(path)?.front?.internal === true) return true
  return (catalog.book.internal_areas ?? []).some((area) => path.startsWith(`${area}/`))
}

// error and warning add a message about node to the file; render() turns them
// into {level, file, line, message}.
export function error (file, node, message) {
  file.message(message, node).fatal = true
}
export function warning (file, node, message) {
  file.message(message, node).fatal = false
}
