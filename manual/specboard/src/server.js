// The HTTP server: the screen's shell (client/), the request and page routes,
// and the seams the other modules mount on. It listens on loopback only; a
// studio preview is the way in, and its X-Jam-User header names the viewer
// and X-Jam-UI-Origins the Jam UI's origins: only those, and the board
// itself, may frame it, and only those hear its jam-point messages.
import { EventEmitter } from 'node:events'
import { existsSync } from 'node:fs'
import { mkdir, readFile, writeFile } from 'node:fs/promises'
import { createServer } from 'node:http'
import { dirname, extname, join, relative, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import * as books from './books.js'
import * as config from './config.js'
import * as requests from './requests.js'
import * as cosync from './cosync.js'
import * as preview from './preview.js'
import * as marks from './marks.js'
import * as check from './check.js'
import * as checkpoints from './checkpoints.js'

const CLIENT = join(dirname(fileURLToPath(import.meta.url)), '..', 'client')
const TYPES = { '.html': 'text/html; charset=utf-8', '.css': 'text/css; charset=utf-8', '.js': 'text/javascript; charset=utf-8' }
// A page is small; a body over this is a mistake or abuse.
const MAX_BODY = 4 << 20

export const viewer = (req) => req.headers['x-jam-user'] || 'unknown'

// An origin as Jam's ui-origins has it: scheme, host and port, no path.
const ORIGIN = /^https?:\/\/[A-Za-z0-9.-]+(:\d{1,5})?$/

// uiOrigins is the Jam UI's origins, from the preview's X-Jam-UI-Origins
// (space-separated); none without it, and never one that isn't an origin.
export const uiOrigins = (req) => (req.headers['x-jam-ui-origins'] || '').split(' ').filter((o) => ORIGIN.test(o))

// frameAncestors is the Content-Security-Policy that lets only the board
// itself ('self': the screen frames the page) and the Jam UI frame it.
export const frameAncestors = (req) => ["frame-ancestors 'self'", ...uiOrigins(req)].join(' ')

class HTTPError extends Error {
  constructor (status, message) {
    super(message)
    this.status = status
  }
}

// fileIn is the absolute path of a file of a request's worktree, named by
// its path there, refusing anything outside the books (metafore/books/) and
// the request's own directory (metafore/requests/<id>/).
export function fileIn (wt, id, file) {
  const abs = resolve(wt, file)
  const rel = relative(wt, abs).split(sep).join('/')
  const inside = (dir) => rel.startsWith(`${dir}/`) && rel.length > dir.length + 1
  if (rel.split('/').includes('..') || !(inside(config.BOOKS) || inside(requests.dirOf(id)))) throw new Error(`not a file of the books or the request: ${file}`)
  return abs
}

// createApp builds the server's routes for the repository at root; listen
// starts it. session is the name an edit on disk is credited to; `bundle`
// returns the screen's script and `client(name)` another file of client/
// (bin/specboard's are in the executable); `mmdc` is another mmdc for the
// preview's diagrams; checkpoints overrides the checkpoints module's timing
// (tests); `options` holds other modules' own, by module name (cosync:
// {delay, idle}). app.config is the root's specboard.yml (config.js); a
// request's own is requests.configOf.
export async function createApp ({ root, session = 'session', log = console.warn, bundle = bundleClient, client = readClient, mmdc = null, checkpoints: checkpointTiming = {}, options = {} }) {
  const routes = []
  const app = {
    root,
    config: await config.load(root),
    session,
    log,
    client,
    mmdc,
    checkpoints: checkpointTiming,
    options,
    events: new EventEmitter(),
    viewer,
    HTTPError,
    // page is a file of an open request, a page in the books or in the
    // request's directory: its path in the worktree, normalized, and its
    // absolute path; or an HTTPError.
    page: async (id, file) => {
      const dir = await wt(id)
      let abs
      try {
        abs = fileIn(dir, id, file || '')
      } catch (err) {
        throw new HTTPError(400, err.message)
      }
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

  const wt = async (id) => {
    if (!requests.ID.test(id) || !(await requests.read(root, id))) throw new HTTPError(404, `no open request ${id}`)
    const dir = requests.worktree(root, id)
    if (!existsSync(dir)) throw new HTTPError(404, `no open request ${id}`)
    return dir
  }
  app.worktree = wt
  const opened = (req, out) => {
    app.events.emit('request-opened', { id: out.id, created: out.created, by: viewer(req) })
    return out
  }

  app.route('GET', '/', async () => ({ type: TYPES['.html'], body: await client('index.html') }))
  app.route('GET', '/style.css', async () => ({ type: TYPES['.css'], body: await client('style.css') }))
  app.route('GET', '/app.js', async () => ({ type: TYPES['.js'], body: clientJS }))
  // origins: where the screen posts jam-point (client/app.js, point).
  app.route('GET', '/api/me', async ({ req }) => ({ name: viewer(req), origins: uiOrigins(req) }))
  app.route('GET', '/api/requests', async () => ({ requests: await requests.list(root) }))
  // What Open lists: the requests on main and the request branches on origin.
  app.route('GET', '/api/requests/available', async () => ({ requests: await requests.available(root) }))
  // New request: {id, title, changelog}.
  app.route('POST', '/api/requests', async ({ req, body }) => {
    try {
      return opened(req, await requests.create(root, { id: body.id, title: body.title, changelog: body.changelog }))
    } catch (err) {
      throw new HTTPError(400, err.message)
    }
  })
  app.route('POST', '/api/requests/:id/open', async ({ req, params }) => {
    try {
      return opened(req, await requests.open(root, params.id))
    } catch (err) {
      throw new HTTPError(400, err.message)
    }
  })
  app.route('POST', '/api/requests/:id/close', async ({ params, body }) => {
    await wt(params.id)
    await app.cosync.flush(params.id)
    try {
      await requests.close(root, params.id, { force: !!body.force })
    } catch (err) {
      throw new HTTPError(err.code === 'DIRTY' ? 409 : 400, err.message)
    }
    await app.cosync.drop(params.id)
    app.events.emit('request-closed', { id: params.id })
    return {}
  })
  // The request's title, changelog line and after, and the books' trees
  // with it applied.
  app.route('GET', '/api/requests/:id/tree', async ({ params }) => {
    await wt(params.id)
    const catalog = await app.preview.catalog(params.id)
    await catalog.settled()
    const { title, changelog } = await requests.fields(root, params.id)
    return { title, changelog, changes: catalog.changes, titles: Object.fromEntries(catalog.titles), generation: catalog.generation, books: books.tree(catalog) }
  })
  // A page's attachments (its prototypes), served as is, with the request
  // applied: the request's new ones too.
  app.route('GET', '/files/:id/(.+/attachments/[^/]+|attachments/[^/]+)', async ({ params }) => {
    await wt(params.id)
    const catalog = await app.preview.catalog(params.id)
    const path = params[0]
    const b = catalog.bookOf(path)
    const file = b && catalog.state(b.book).catalog?.files.get(b.path)
    if (!file) throw new HTTPError(404, 'no such attachment')
    // A prototype runs its scripts in an origin of its own, not the API's.
    return {
      type: TYPES[extname(path)] || 'application/octet-stream',
      headers: { 'content-security-policy': 'sandbox allow-scripts allow-forms allow-modals' },
      body: file.read(),
    }
  })

  for (const m of [cosync, preview, marks, check, checkpoints]) m.mount(app)

  app.handle = async (req, res) => {
    const url = new URL(req.url, 'http://specboard')
    res.setHeader('content-security-policy', frameAncestors(req))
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
        // A route's own CSP goes beside frame-ancestors: browsers enforce both.
        const { 'content-security-policy': csp, ...headers } = out.headers || {}
        if (csp) res.appendHeader('content-security-policy', csp)
        res.writeHead(200, { 'content-type': out.type, 'cache-control': 'no-store', ...headers })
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
    await mkdir(requests.stateDir(root), { recursive: true })
    const server = createServer((req, res) => app.handle(req, res))
    app.events.emit('server', server)
    await new Promise((resolve, reject) => server.once('error', reject).listen(port, '127.0.0.1', resolve))
    // The port it got (port 0 picks one), for `just specboard tidy`.
    await writeFile(join(requests.stateDir(root), 'server.json'), JSON.stringify({ port: server.address().port }, null, 2) + '\n')
    return server
  }
  return app
}

function readClient (name) {
  return readFile(join(CLIENT, name))
}

// bundleClient bundles client/app.js and its packages for the browser.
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
