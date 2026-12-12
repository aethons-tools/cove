// render(catalog, path, options): one page of a catalog to HTML
// (book-build.md, "Rendering a page").
import remarkRehype from 'remark-rehype'
import { defListHastHandlers } from 'remark-definition-list'
import rehypeSlug from 'rehype-slug'
import rehypeStringify from 'rehype-stringify'
import { parser } from './lib/tree.js'
import frontmatter from './plugins/frontmatter.js'
import requests from './plugins/requests.js'
import overlay from './plugins/overlay.js'
import internal from './plugins/internal.js'
import links from './plugins/links.js'
import images from './plugins/images.js'
import diagrams from './plugins/diagrams.js'
import changes from './plugins/changes.js'
import blocks, { tableHtml } from './plugins/blocks.js'
import places from './plugins/places.js'

const BUILDS = ['team', 'customer']

// render returns {html, title, messages: [{level, file, line, message}], files,
// sites?}: files is the catalog files the page uses (images.js), and sites
// goal's change sites, when options.compare is given (changes.js).
// options: {build: 'team'|'customer', compare?: {text}, places?: boolean,
// diagrams?: {missing_browser: 'error'|'note'}, overlay?: {titles?: Map<id,
// title>}}: overlay renders the markers of a page requests/overlay.js has
// marked (plugins/overlay.js); places marks where each block and text comes
// from (plugins/places.js), from the page's places when it has them.
export async function render (catalog, path, options = {}) {
  const page = catalog.pages.get(path)
  if (!page) throw new Error(`render: no page ${path} in the catalog`)
  const build = options.build ?? 'team'
  if (!BUILDS.includes(build)) throw new Error(`render: build must be team or customer, not ${build}`)
  const context = { ...options, catalog, path, page, build }
  const processor = parser()
    .use(frontmatter, context)
    .use(requests, context)
    .use(overlay, context)
    .use(internal, context)
    .use(links, context)
    .use(images, context)
    .use(diagrams, context)
    .use(changes, context)
    .use(blocks, context)
    // blocks.js has dropped all raw HTML but the books' tables, which
    // tableHtml parses and checks.
    .use(remarkRehype, { handlers: defListHastHandlers, allowDangerousHtml: true })
    .use(tableHtml)
    .use(rehypeSlug)
  if (options.places) processor.use(places, context)
  processor.use(rehypeStringify)
  const file = await processor.process({ path, value: page.text })
  const messages = file.messages.map((m) => ({
    level: m.fatal ? 'error' : 'warning',
    file: path,
    line: m.line ?? 1,
    message: m.reason
  }))
  const result = { html: String(file), title: file.data.title ?? page.title, messages, files: [...file.data.files].sort() }
  if (file.data.sites) result.sites = file.data.sites
  return result
}
