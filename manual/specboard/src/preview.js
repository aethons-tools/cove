// Preview: renders the open page as the team site does, on each edit, into
// the Page tab. Each open topic has its books' Antora catalog (catalog.js),
// loaded at start and kept in step as pages, images and attachments come and
// go, so an xref to a new page resolves at once. Mermaid diagrams render on
// request (the screen asks after a pause), in a worker. Dropping an image on
// the editor saves it under the module's images/.
//
// The comparison with goal (marks.js) plugs in as app.preview.compare.
import { existsSync } from 'node:fs'
import { mkdir, readFile, writeFile } from 'node:fs/promises'
import { dirname, extname, join } from 'node:path'
import { Worker } from 'node:worker_threads'
import { Catalog } from './catalog.js'
import { bookOf } from './config.js'
import { diagrams, render } from './render.js'
import * as topics from './topics.js'
import * as ui from './ui.js'

const IMAGE = /\.(png|jpe?g|gif|svg|webp)$/
// A dropped image over this is a mistake: the books are in git.
const MAX_IMAGE = 16 << 20
// The rendered diagrams a topic's catalog keeps: each edit of a diagram
// adds one, so the oldest go.
const KEEP_DIAGRAMS = 200
const UI_TYPES = { '.css': 'text/css; charset=utf-8', '.woff': 'font/woff', '.woff2': 'font/woff2', '.ttf': 'font/ttf', '.svg': 'image/svg+xml', '.png': 'image/png' }

// imageName makes a dropped file's name safe for the module's images/.
export function imageName (name) {
  const base = String(name || '').toLowerCase().replace(/[^a-z0-9._-]+/g, '-').replace(/^[-.]+/, '')
  if (!IMAGE.test(base)) throw new Error(`${JSON.stringify(name)} is not an image (${IMAGE.source})`)
  return base
}

// prune drops the oldest rendered diagrams from catalog beyond keep, except
// those html shows.
export function prune (catalog, html, keep = KEEP_DIAGRAMS) {
  const all = catalog.catalog.getFiles((f) => f.src.family === 'image' && !f.src.file && f.src.relative.startsWith('_diagrams/'))
  for (const f of all.slice(0, Math.max(0, all.length - keep))) {
    if (!html.includes(f.src.relative)) catalog.catalog.removeFile(f)
  }
}

export function mount (app) {
  const catalogs = new Map() // topic → Promise<Catalog>
  // The comparison with the page on goal (the marks module fills it in):
  // async ({ topic, file, text, diagrams }) → {title, html} with the page's
  // change sites, or null for a page with no difference.
  app.preview = { compare: null, catalog: (topic) => catalogOf(topic) }

  function catalogOf (topic) {
    if (!catalogs.has(topic)) {
      const loading = topics.configOf(app.root, topic).then((cfg) => new Catalog(topics.worktree(app.root, topic), cfg).load()).then((c) => {
        c.watch()
        return c
      })
      loading.catch(() => catalogs.delete(topic))
      catalogs.set(topic, loading)
    }
    return catalogs.get(topic)
  }
  async function sync ({ topic }) {
    if (catalogs.has(topic)) await (await catalogs.get(topic)).sync()
  }
  function drop ({ topic }) {
    const c = catalogs.get(topic)
    catalogs.delete(topic)
    c?.then((c) => c.close(), () => {})
  }

  // Each open topic's catalog loads at start.
  topics.list(app.root).then((all) => {
    for (const t of all) {
      if (existsSync(topics.worktree(app.root, t.topic))) catalogOf(t.topic).catch((err) => app.log(`specboard: the catalog of ${t.topic}: ${err.message}`))
    }
  }, () => {})
  app.events.on('topic-opened', ({ topic }) => catalogOf(topic).catch(() => {}))
  app.events.on('topic-closed', drop)
  for (const e of ['page-added', 'page-removed']) app.events.on(e, (ev) => sync(ev).catch(() => {}))

  // Diagrams: diagrams.js with the books' mmdc (manual/node_modules) and
  // cache (manual/build/diagrams), warmed in a worker; relative paths are
  // from the playbook's folder. With no headless Chrome, a diagram shows its
  // source with a note (missing_browser: note). options.preview.worker starts
  // another worker with the config (bin/specboard's, from the executable);
  // options.preview.diagrams adds to the config (the tests' missing Chrome).
  const diagramConfig = { playbookDir: dirname(join(app.root, app.config.playbook)), cacheDir: join(app.root, 'manual', 'build', 'diagrams'), mmdc: app.mmdc, missingBrowser: 'note', ...app.options.preview?.diagrams }
  let ext = null
  let worker = null
  const waiting = new Map()
  let seq = 0
  function warm (wt, path, text) {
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
      worker.postMessage({ id, wt, path, text })
    })
  }
  app.events.on('server', (server) => server.on('close', () => {
    for (const topic of catalogs.keys()) drop({ topic })
    worker?.terminate()
  }))

  // POST {file, text, diagrams} renders the page at file with text as its
  // source: {title, html, url, unresolved, diagrams}. diagrams is 'draft'
  // (Mermaid blocks show as source), 'rendered', or the error that kept them
  // from rendering.
  app.route('POST', '/api/topics/:topic/render', async ({ params, body }) => {
    const wt = await app.worktree(params.topic)
    if (typeof body.file !== 'string' || typeof body.text !== 'string') throw new app.HTTPError(400, 'the body needs a file and a text')
    const catalog = await catalogOf(params.topic)
    await catalog.settled()
    if (!catalog.page(body.file)) await catalog.sync()
    if (!catalog.page(body.file)) throw new app.HTTPError(404, `${body.file} is not a page of a book`)
    let state = 'draft'
    if (body.diagrams && /^\[mermaid\b/m.test(body.text)) {
      const error = await warm(wt, body.file, body.text)
      if (error) {
        state = error
      } else {
        ext ??= diagrams(diagramConfig)
        state = 'rendered'
      }
    }
    const drawn = state === 'rendered' ? ext : null
    // A page that differs from goal renders with its change sites; without
    // them when the comparison fails (no origin/goal, say).
    const compared = app.preview.compare && await app.preview.compare({ topic: params.topic, file: body.file, text: body.text, diagrams: drawn }).catch((err) => {
      app.log(`specboard: ${params.topic}: comparing ${body.file} with goal: ${err.message}`)
      return null
    })
    const out = compared ? { ...compared, url: catalog.page(body.file).pub.url } : render(catalog, body.file, body.text, { diagrams: drawn })
    if (state === 'rendered') prune(catalog, out.html)
    const html = out.html
    return { title: out.title, html, url: out.url, unresolved: (html.match(/class="xref unresolved/g) || []).length, diagrams: state }
  })

  // GET ?url=<site URL> names the page published there: {file}, or {file: null}.
  app.route('GET', '/api/topics/:topic/page-at', async ({ params, query }) => {
    await app.worktree(params.topic)
    const file = (await catalogOf(params.topic)).byUrl(query.get('url') || '')
    return { file: file?.src.family === 'page' ? file.src.file : null }
  })

  // The frame the Page tab renders into, and the site's styles.
  app.route('GET', '/preview.html', async () => ({ type: 'text/html; charset=utf-8', body: await app.client('preview.html') }))
  let styles = null
  app.route('GET', '/ui/(.+)', async ({ params }) => {
    styles ??= ui.load(app.root, app.log)
    const data = styles.get(params[0])
    if (!data) throw new app.HTTPError(404, 'not found')
    return { type: UI_TYPES[extname(params[0])] || 'application/octet-stream', headers: { 'cache-control': 'max-age=3600' }, body: data }
  })

  // A topic's published files by their site URL, the base of a rendered
  // page's links: its images (and diagrams) and attachments.
  app.route('GET', '/site/:topic/(.+)', async ({ params }) => {
    await app.worktree(params.topic)
    const file = (await catalogOf(params.topic)).byUrl('/' + params[0])
    if (!file || file.src.family === 'page') throw new app.HTTPError(404, 'not found')
    return {
      type: file.mediaType || 'application/octet-stream',
      headers: { 'content-security-policy': 'sandbox allow-scripts allow-forms allow-modals' },
      body: file.contents,
    }
  })

  // PUT ?page=<file>&name=<name>, the image's bytes as the body: saves it
  // under the page's module's images/ (as name, or name-2… when that is
  // taken) and returns {file, name}.
  app.route('PUT', '/api/topics/:topic/image', async ({ req, params, query, body }) => {
    const wt = await app.worktree(params.topic)
    const page = query.get('page') || ''
    const book = bookOf(await topics.configOf(app.root, params.topic), page)
    const m = book && /^modules\/([A-Za-z0-9_-]+)\/pages\//.exec(page.slice(book.length + 1))
    if (!m || page.split('/').includes('..')) throw new app.HTTPError(400, `${JSON.stringify(page)} is not a page`)
    let name
    try {
      name = imageName(query.get('name'))
    } catch (err) {
      throw new app.HTTPError(400, err.message)
    }
    if (!body.length) throw new app.HTTPError(400, 'the image is empty')
    const dir = join(wt, book, 'modules', m[1], 'images')
    const ext = extname(name)
    const stem = name.slice(0, -ext.length)
    await mkdir(dir, { recursive: true })
    // wx: an upload never replaces an image, not even one saved at the same moment.
    for (let n = 2; ; n++) {
      try {
        await writeFile(join(dir, name), body, { flag: 'wx' })
        break
      } catch (err) {
        if (err.code !== 'EEXIST') throw err
        name = `${stem}-${n}${ext}`
      }
    }
    const file = `${book}/modules/${m[1]}/images/${name}`
    // The event first: the image is the person's even if the sync fails.
    app.events.emit('image-added', { topic: params.topic, file, by: app.viewer(req) })
    await sync({ topic: params.topic })
    return { file, name }
  }, { raw: true, maxBody: MAX_IMAGE })
}
