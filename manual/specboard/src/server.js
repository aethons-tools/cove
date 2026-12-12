// The HTTP server: the screen's shell (client/), the topic and page routes,
// and the seams the other modules mount on. It listens on loopback only; a
// studio preview is the way in, and its X-Jam-User header names the viewer.
import { EventEmitter } from 'node:events'
import { existsSync } from 'node:fs'
import { mkdir, readFile, writeFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { dirname, extname, join, relative, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import * as books from './books.js'
import * as config from './config.js'
import * as topics from './topics.js'
import { post } from './jam.js'
import * as cosync from './cosync.js'
import * as preview from './preview.js'
import * as marks from './marks.js'
import * as check from './check.js'
import * as comments from './comments.js'
import * as checkpoints from './checkpoints.js'

const CLIENT = join(dirname(fileURLToPath(import.meta.url)), '..', 'client')
const TYPES = { '.html': 'text/html; charset=utf-8', '.css': 'text/css; charset=utf-8', '.js': 'text/javascript; charset=utf-8' }
// A page is small; a body over this is a mistake or abuse.
const MAX_BODY = 4 << 20

export const viewer = (req) => req.headers['x-jam-user'] || 'unknown'

class HTTPError extends Error {
  constructor (status, message) {
    super(message)
    this.status = status
  }
}

// createApp builds the server's routes for the repository at root; listen
// starts it. `to` is the conversation topics post to by default; session
// is the name an edit on disk is credited to; `bundle` returns the screen's
// script and `client(name)` another file of client/ (bin/specboard's are
// in the executable); `mmdc` is another mmdc for
// the preview's diagrams (the tests' fake); checkpoints overrides the
// checkpoints module's timing (tests); `options` holds other modules' own,
// by module name (cosync: {delay, idle}). app.config is the root's
// specboard.yml (config.js); a topic's own is topics.configOf.
export async function createApp ({ root, to, session = 'session', log = console.warn, bundle = bundleClient, client = readClient, mmdc = null, checkpoints: checkpointTiming = {}, options = {} }) {
  const routes = []
  const app = {
    root,
    config: await config.load(root),
    to,
    session,
    log,
    client,
    mmdc,
    checkpoints: checkpointTiming,
    options,
    events: new EventEmitter(),
    post,
    viewer,
    HTTPError,
    // page is a page in an open topic: its file in the worktree, normalized,
    // and its absolute path; or an HTTPError.
    page: async (topic, file) => {
      const dir = await wt(topic)
      const abs = fileOf(dir, file, await topics.configOf(root, topic))
      return { file: relative(dir, abs).split(sep).join('/'), abs }
    },
    // route adds a handler. A route with raw gets its body as a Buffer of up
    // to maxBody bytes, not as JSON.
    route (method, pattern, handler, { raw = false, maxBody = MAX_BODY } = {}) {
      const keys = []
      const re = new RegExp('^' + pattern.replace(/:(\w+)/g, (_, k) => { keys.push(k); return '([^/]+)' }) + '$')
      routes.push({ method, re, keys, handler, raw, maxBody })
    },
  }
  const clientJS = await bundle()

  const wt = async (topic) => {
    if (!topics.TOPIC.test(topic) || !(await topics.read(root, topic))) throw new HTTPError(404, `no open topic ${topic}`)
    const dir = topics.worktree(root, topic)
    if (!existsSync(dir)) throw new HTTPError(404, `no open topic ${topic}`)
    return dir
  }
  app.worktree = wt
  const fileOf = (dir, file, cfg) => {
    try {
      return books.pageFile(dir, file || '', cfg.books)
    } catch (err) {
      throw new HTTPError(400, err.message)
    }
  }

  app.route('GET', '/', async () => ({ type: TYPES['.html'], body: await client('index.html') }))
  app.route('GET', '/style.css', async () => ({ type: TYPES['.css'], body: await client('style.css') }))
  app.route('GET', '/app.js', async () => ({ type: TYPES['.js'], body: clientJS }))
  app.route('GET', '/api/me', async ({ req }) => ({ name: viewer(req) }))
  app.route('GET', '/api/topics', async () => ({ topics: await topics.list(root) }))
  app.route('POST', '/api/topics', async ({ req, body }) => {
    let out
    try {
      out = await topics.open(root, { topic: body.topic, title: body.title, change: body.change || null }, { log })
    } catch (err) {
      throw new HTTPError(400, err.message)
    }
    app.events.emit('topic-opened', { topic: out.topic, reopened: out.reopened, by: viewer(req) })
    return out
  })
  app.route('POST', '/api/topics/:topic/close', async ({ params, body }) => {
    await wt(params.topic)
    await app.cosync.flush(params.topic)
    try {
      await topics.close(root, params.topic, { force: !!body.force })
    } catch (err) {
      throw new HTTPError(err.code === 'DIRTY' ? 409 : 400, err.message)
    }
    await app.cosync.drop(params.topic)
    app.events.emit('topic-closed', { topic: params.topic })
    return {}
  })
  app.route('GET', '/api/topics/:topic/tree', async ({ params }) => {
    const dir = await wt(params.topic)
    // A Markdown book's tree is the preview's catalog of it, synced with its
    // nav files: the book build reads a book in seconds, so it reads one
    // again only when its files or its nav changed.
    const catalog = await app.preview?.catalog(params.topic)
    await catalog?.settled()
    await catalog?.sync({ nav: true })
    const out = await books.tree(dir, (await topics.configOf(root, params.topic)).books, { catalog })
    return { books: app.flags ? await app.flags(params.topic, out) : out }
  })
  app.route('POST', '/api/topics/:topic/pages', async ({ req, params, body }) => {
    let out
    try {
      out = await books.newPage(await wt(params.topic), body, { books: (await topics.configOf(root, params.topic)).books })
    } catch (err) {
      throw err instanceof HTTPError ? err : new HTTPError(400, err.message)
    }
    app.events.emit('page-added', { topic: params.topic, files: out.touched, by: viewer(req) })
    return { file: out.file }
  })
  app.route('DELETE', '/api/topics/:topic/page', async ({ req, params, query }) => {
    const dir = await wt(params.topic)
    const cfg = await topics.configOf(root, params.topic)
    let files
    try {
      files = await books.removePage(dir, query.get('file') || '', cfg.books)
    } catch (err) {
      throw new HTTPError(400, err.message)
    }
    await app.cosync.drop(params.topic, fileOf(dir, query.get('file'), cfg))
    app.events.emit('page-removed', { topic: params.topic, files, by: viewer(req) })
    return {}
  })
  // A module's attachments (its prototypes), served as is.
  app.route('GET', '/files/:topic/(.+/attachments/[^/]+)', async ({ params }) => {
    const abs = fileOf(await wt(params.topic), params[0], await topics.configOf(root, params.topic))
    if (!existsSync(abs)) throw new HTTPError(404, 'no such attachment')
    // A prototype runs its scripts in an origin of its own, not the API's.
    return {
      type: TYPES[extname(abs)] || 'application/octet-stream',
      headers: { 'content-security-policy': 'sandbox allow-scripts allow-forms allow-modals' },
      body: await readFile(abs),
    }
  })

  for (const m of [cosync, preview, marks, check, comments, checkpoints]) m.mount(app)

  app.handle = async (req, res) => {
    const url = new URL(req.url, 'http://specboard')
    const r = routes.find((r) => r.method === req.method && r.re.test(url.pathname))
    try {
      if (!r) throw new HTTPError(404, 'not found')
      const m = r.re.exec(url.pathname)
      const params = {}
      m.slice(1).forEach((v, i) => {
        try {
          params[r.keys[i] ?? i - r.keys.length] = decodeURIComponent(v)
        } catch {
          throw new HTTPError(400, 'malformed escape in the path')
        }
      })
      let body = {}
      if (req.method !== 'GET' && req.method !== 'DELETE') {
        const chunks = []
        let size = 0
        for await (const c of req) {
          size += c.length
          if (size > r.maxBody) throw new HTTPError(413, `the body is over ${r.maxBody} bytes`)
          chunks.push(c)
        }
        if (r.raw) {
          body = Buffer.concat(chunks)
        } else {
          try {
            body = chunks.length ? JSON.parse(Buffer.concat(chunks)) : {}
          } catch {
            throw new HTTPError(400, 'the body is not JSON')
          }
          if (body === null || typeof body !== 'object' || Array.isArray(body)) throw new HTTPError(400, 'the body is not a JSON object')
        }
      }
      const out = await r.handler({ req, params, query: url.searchParams, body })
      if (out && out.type) {
        res.writeHead(200, { 'content-type': out.type, 'cache-control': 'no-store', ...out.headers })
        res.end(out.body)
      } else {
        res.writeHead(200, { 'content-type': 'application/json' })
        res.end(JSON.stringify(out ?? {}))
      }
    } catch (err) {
      const status = err.status || 500
      if (status === 500) log(`specboard: ${req.method} ${url.pathname}: ${err.stack || err}`)
      res.writeHead(status, { 'content-type': 'application/json' })
      res.end(JSON.stringify({ error: err.message }))
    }
  }

  app.listen = async (port) => {
    await mkdir(topics.stateDir(root), { recursive: true })
    const server = createServer((req, res) => app.handle(req, res))
    app.events.emit('server', server)
    await new Promise((resolve, reject) => server.once('error', reject).listen(port, '127.0.0.1', resolve))
    // The port it got (port 0 picks one), for `just specboard tidy`.
    await writeFile(join(topics.stateDir(root), 'server.json'), JSON.stringify({ to, port: server.address().port }, null, 2) + '\n')
    return server
  }
  return app
}

function readClient (name) {
  return readFile(join(CLIENT, name))
}

// bundleClient bundles client/app.js and its CodeMirror packages for the
// browser.
async function bundleClient () {
  const { build } = await import('esbuild')
  const out = await build({
    entryPoints: [join(CLIENT, 'app.js')],
    bundle: true,
    format: 'esm',
    minify: true,
    write: false,
    logLevel: 'error',
  })
  return out.outputFiles[0].contents
}
