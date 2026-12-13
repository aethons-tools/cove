// Preview: renders the open page with the request applied, its changes
// marked, as the books' site does, into the Page tab (manual-specboard.md,
// "The rendered page"). Each open request has its books' catalog
// (catalog.js), loaded at start and read again when a file in its worktree's
// metafore/ changes, so a link to a new page resolves at once. Mermaid
// diagrams render on request (the screen asks once the draft shows), in a
// worker.
import { existsSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import { extname, join } from 'node:path'
import { Worker } from 'node:worker_threads'
import { Catalog } from './catalog.js'
import { MERMAID, bookbuild, renderMarkdown, unescapeAttr } from './render.js'
import * as requests from './requests.js'
import * as ui from './ui.js'

// The rendered diagrams a request's catalog keeps: each diagram adds one, so
// the oldest go.
const KEEP_DIAGRAMS = 200
const TYPES = { '.png': 'image/png', '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg', '.gif': 'image/gif', '.svg': 'image/svg+xml', '.webp': 'image/webp', '.html': 'text/html; charset=utf-8', '.pdf': 'application/pdf' }
const UI_TYPES = { '.css': 'text/css; charset=utf-8', '.js': 'text/javascript; charset=utf-8', '.woff': 'font/woff', '.woff2': 'font/woff2', '.ttf': 'font/ttf', '.svg': 'image/svg+xml', '.png': 'image/png' }

// LEFT says why overlay() left a request out, so its pages render as-is.
export const LEFT = {
  unknown: () => 'it has no request.yml',
  broken: () => 'its request.yml can\'t be read',
  errors: () => 'it has format errors (just request check lists them)',
  conflict: (ids) => `it is in conflict with ${ids.join(', ')}`,
  'not-after': (ids) => `it has anchors in the text of ${ids.join(', ')}, not in its after`,
  after: (ids) => `it is after ${ids.join(', ')}, left out`,
  cycle: () => 'its after goes round',
}

// prune drops the oldest rendered diagrams from a book's catalog files
// beyond keep, except those html shows.
export function prune (files, html, keep = KEEP_DIAGRAMS) {
  const all = [...files.keys()].filter((k) => /(^|\/)_diagrams\//.test(k))
  for (const k of all.slice(0, Math.max(0, all.length - keep))) {
    if (!html.includes(k.slice(k.lastIndexOf('_diagrams/')))) files.delete(k)
  }
}

export function mount (app) {
  const catalogs = new Map() // request id → Promise<Catalog>
  app.preview = { catalog: (id) => catalogOf(id) }

  function catalogOf (id) {
    if (!catalogs.has(id)) {
      const c = new Catalog(requests.worktree(app.root, id), id, { tmp: join(requests.stateDir(app.root), 'tmp', 'catalogs'), log: app.log, ...(app.options.preview?.load && { load: app.options.preview.load }) })
      const loading = c.load().then(() => {
        // The editors render the page again when its files change.
        c.watch(() => app.cosync.notify(id, c.generation))
        return c
      })
      loading.catch(() => catalogs.delete(id))
      catalogs.set(id, loading)
    }
    return catalogs.get(id)
  }
  function drop ({ id }) {
    const c = catalogs.get(id)
    catalogs.delete(id)
    c?.then((c) => c.close(), () => {})
  }

  // resync reads a request's files again now, and tells its editors.
  app.preview.resync = async (id) => {
    const c = await catalogOf(id)
    await c.sync()
    await app.cosync.notify(id, c.generation)
  }

  // Each open request's catalog loads at start.
  requests.list(app.root).then((all) => {
    for (const r of all) {
      if (existsSync(requests.worktree(app.root, r.id))) catalogOf(r.id).catch((err) => app.log(`specboard: the catalog of ${r.id}: ${err.message}`))
    }
  }, () => {})
  app.events.on('request-opened', ({ id }) => catalogOf(id).catch(() => {}))
  app.events.on('request-closed', drop)

  // Diagrams: the book build's diagrams plugin with the books' mmdc
  // (manual/node_modules) and cache (manual/build/diagrams), warmed in a
  // worker. With no headless Chrome, a diagram shows its source with a note.
  // options.preview.worker starts another worker with the config
  // (bin/specboard's, from the executable); options.preview.load loads the
  // book build for the catalogs (the tests' counting one).
  const diagramConfig = { cache_dir: join(app.root, 'manual', 'build', 'diagrams'), ...(app.mmdc && { mmdc: app.mmdc }) }
  let worker = null
  const waiting = new Map()
  let seq = 0
  function warm (job) {
    if (!worker) {
      worker = app.options.preview?.worker?.(diagramConfig) ?? new Worker(new URL('./diagram-worker.js', import.meta.url), { workerData: diagramConfig })
      worker.unref()
      worker.on('message', ({ id, error }) => { waiting.get(id)?.(error); waiting.delete(id) })
      worker.on('error', (err) => {
        for (const done of waiting.values()) done(err.message)
        waiting.clear()
        worker = null
      })
    }
    const id = ++seq
    return new Promise((resolve) => {
      waiting.set(id, resolve)
      worker.postMessage({ id, ...job })
    })
  }
  app.events.on('server', (server) => server.on('close', () => {
    for (const id of catalogs.keys()) drop({ id })
    worker?.terminate()
  }))

  // POST {file, diagrams} renders the page at file (its path under
  // metafore/books/) with the request applied and marked: {title, html, url,
  // unresolved, messages, diagrams, mermaid, left, generation, source,
  // sources, anchors, added}. Each block and text of html has its place
  // (data-place); source is the page's own text's file in the worktree,
  // sources the texts the places name (`p`, the page's own, and `s:<req>/<slot>`
  // each slot's), anchors the anchors in the page's own text of the requests
  // not applied ({req, slot, kind, start, end}), and added the request that
  // adds the page, or null. unresolved
  // counts the links that name no page or section; diagrams is 'draft'
  // (Mermaid fences show as source), 'rendered', or the error that kept them
  // from rendering, and mermaid whether the page has any. left is why the
  // request renders as-is (overlay left it out), or null; generation counts
  // the catalog's reads, for the screen to render again when it moves.
  app.route('POST', '/api/requests/:id/render', async ({ params, body }) => {
    await app.worktree(params.id)
    if (typeof body.file !== 'string') throw new app.HTTPError(400, 'the body needs a file')
    const catalog = await catalogOf(params.id)
    await catalog.settled()
    if (catalog.unavailable) throw new app.HTTPError(503, `the book build did not load (fix it, then restart the whiteboard): ${catalog.unavailable}`)
    if (catalog.unapplied) throw new app.HTTPError(503, `applying ${params.id}: ${catalog.unapplied}`)
    if (catalog.error(body.file)) throw new app.HTTPError(422, catalog.error(body.file))
    const page = catalog.page(body.file)
    if (!page) throw new app.HTTPError(404, `${body.file} is not a page of a book`)
    const { path, dir, url } = page
    const text = page.catalog.pages.get(path).text
    const overlay = { titles: catalog.titles }
    const mermaid = MERMAID.test(text)
    let state = 'draft'
    if (body.diagrams && mermaid) {
      const error = await warm({ dir, path, text, titles: catalog.titles })
      state = error || 'rendered'
    }
    const drawn = state === 'rendered' && diagramConfig
    let out
    try {
      out = await renderMarkdown(page.catalog, path, { diagrams: drawn, overlay })
    } catch (err) {
      if (!drawn) throw err
      // The diagrams failed here though the worker drew them: show the page.
      state = err.message
      out = await renderMarkdown(page.catalog, path, { overlay })
    }
    if (state === 'rendered') prune(page.catalog.files, out.html)
    const left = catalog.left && `${params.id} renders as-is: ${(LEFT[catalog.left.reason] ?? (() => catalog.left.reason))(catalog.left.with)}`
    const source = catalog.source(body.file)
    const own = await readFile(join(requests.worktree(app.root, params.id), ...source.split('/')), 'utf8').catch(() => '')
    const sources = { p: own }
    for (const m of out.html.matchAll(/data-place="s:([^/"]+)\/([^:"]+):/g)) {
      const text = catalog.requests.get(unescapeAttr(m[1]))?.slots.get(unescapeAttr(m[2]))?.text
      if (text !== undefined) sources[`s:${unescapeAttr(m[1])}/${unescapeAttr(m[2])}`] = text
    }
    const { requests: model } = await bookbuild()
    const anchors = model.findAnchors(own).anchors
      .filter((a) => !catalog.titles.has(a.req))
      .map((a) => ({ req: a.req, slot: a.id, kind: a.kind, start: a.start, end: a.end }))
    return { title: out.title, html: out.html, url, unresolved: out.unresolved, messages: out.messages, diagrams: state, mermaid, left, generation: catalog.generation, source, sources, anchors, added: catalog.added.get(body.file) ?? null }
  })

  // GET ?url=<site URL> names the page published there: {file}, or {file: null}.
  app.route('GET', '/api/requests/:id/page-at', async ({ params, query }) => {
    await app.worktree(params.id)
    const catalog = await catalogOf(params.id)
    return { file: catalog.at(query.get('url') || '')?.page ?? null }
  })

  // The frame the Page tab renders into, and the books' styles.
  app.route('GET', '/preview.html', async () => ({ type: 'text/html; charset=utf-8', body: await app.client('preview.html') }))
  let styles = null
  app.route('GET', '/ui/(.+)', async ({ params }) => {
    styles ??= ui.load(app.root, app.log)
    const data = styles.get(params[0])
    if (!data) throw new app.HTTPError(404, 'not found')
    return { type: UI_TYPES[extname(params[0])] || 'application/octet-stream', headers: { 'cache-control': 'max-age=3600' }, body: data }
  })

  // A request's published files by their site URL, the base of a rendered
  // page's links: its images (and diagrams) and attachments, the request's
  // new ones too.
  app.route('GET', '/site/:id/(.+)', async ({ params }) => {
    await app.worktree(params.id)
    const catalog = await catalogOf(params.id)
    const at = catalog.at('/' + params[0])
    if (!at?.file) throw new app.HTTPError(404, 'not found')
    const headers = { 'content-security-policy': 'sandbox allow-scripts allow-forms allow-modals' }
    return { type: TYPES[extname(at.path).toLowerCase()] || 'application/octet-stream', headers, body: at.file.read() }
  })
}
