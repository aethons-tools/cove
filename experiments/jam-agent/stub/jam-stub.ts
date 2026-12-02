// jam-stub stands in for Jam in the spike: the session-state store
// JamStorage calls (Jam has no such endpoint), a minimal intercom
// (/squawks send/read/commit), and the in-studio agent socket turn_end
// reports to. It keeps session state under JAM_STUB_DIR — outside the
// studio's workspace, as Jam's own store would be — so it survives the
// agent process and its working directory being thrown away.
//
//   JAM_STUB_DIR=/tmp/jam-stub JAM_STUB_PORT=8765 JAM_STUB_TOKEN=t \
//   JAM_STUB_SOCKET=/tmp/jam-stub/agent.sock npx tsx stub/jam-stub.ts

import http from 'node:http'
import { mkdirSync, readFileSync, writeFileSync, rmSync, readdirSync, statSync, existsSync, appendFileSync } from 'node:fs'
import { dirname, join, relative } from 'node:path'

const dir = process.env.JAM_STUB_DIR ?? '/tmp/jam-stub'
const port = Number(process.env.JAM_STUB_PORT ?? 8765)
const token = process.env.JAM_STUB_TOKEN ?? 'stub-token'
const socketPath = process.env.JAM_STUB_SOCKET
const stateDir = join(dir, 'session-state')
const squawksFile = join(dir, 'squawks.jsonl')
mkdirSync(stateDir, { recursive: true })

const log = (m: string) => process.stderr.write(`jam-stub: ${m}\n`)

function body(req: http.IncomingMessage): Promise<Buffer> {
  return new Promise((resolve) => {
    const chunks: Buffer[] = []
    req.on('data', (c) => chunks.push(c))
    req.on('end', () => resolve(Buffer.concat(chunks)))
  })
}

function walk(d: string): string[] {
  if (!existsSync(d)) return []
  return readdirSync(d).flatMap((n) => {
    const p = join(d, n)
    return statSync(p).isDirectory() ? walk(p) : [relative(stateDir, p)]
  })
}

function squawks(): { id: string; from: string; to?: string; body: string }[] {
  if (!existsSync(squawksFile)) return []
  return readFileSync(squawksFile, 'utf8').trim().split('\n').filter(Boolean).map((l) => JSON.parse(l))
}

let cursor = ''
const json = (res: http.ServerResponse, code: number, v: unknown) => {
  res.writeHead(code, { 'content-type': 'application/json' })
  res.end(JSON.stringify(v))
}

http
  .createServer(async (req, res) => {
    if (req.headers.authorization !== `Bearer ${token}`) return json(res, 401, { error: 'unauthorized' })
    const url = new URL(req.url ?? '/', 'http://stub')
    const data = await body(req)
    if (url.pathname === '/session-state' && req.method === 'GET') {
      const prefix = url.searchParams.get('prefix') ?? ''
      return json(res, 200, walk(stateDir).filter((k) => k.startsWith(prefix)).sort())
    }
    if (url.pathname.startsWith('/session-state/')) {
      const key = url.pathname.slice('/session-state/'.length).split('/').map(decodeURIComponent).join('/')
      const file = join(stateDir, key)
      if (!file.startsWith(stateDir + '/')) return json(res, 400, { error: 'bad key' })
      switch (req.method) {
        case 'PUT':
          mkdirSync(dirname(file), { recursive: true })
          writeFileSync(file, data)
          log(`stored ${key} (${data.length} bytes)`)
          return json(res, 200, {})
        case 'GET':
          if (!existsSync(file)) return json(res, 404, { error: 'not found' })
          res.writeHead(200, { 'content-type': 'application/octet-stream' })
          return res.end(readFileSync(file))
        case 'DELETE':
          rmSync(file, { force: true })
          return json(res, 200, {})
      }
    }
    if (url.pathname === '/squawks' && req.method === 'POST') {
      const m = JSON.parse(data.toString())
      const id = String(Date.now())
      appendFileSync(squawksFile, JSON.stringify({ id, from: 'session:jam-agent', to: m.to, body: m.body }) + '\n')
      log(`send to ${m.to}: ${m.body}`)
      return json(res, 200, { id, channel: m.to ?? 'default' })
    }
    if (url.pathname === '/squawks' && req.method === 'GET') {
      return json(res, 200, { squawks: squawks().filter((s) => s.id > cursor) })
    }
    if (url.pathname === '/squawks/commit' && req.method === 'POST') {
      cursor = JSON.parse(data.toString()).up_to
      return json(res, 200, { committed: cursor })
    }
    json(res, 404, { error: `no route ${req.method} ${url.pathname}` })
  })
  .listen(port, '127.0.0.1', () => log(`listening on 127.0.0.1:${port}, state in ${stateDir}`))

// The agent socket: in a real studio jam-studio-agent serves it.
if (socketPath) {
  rmSync(socketPath, { force: true })
  http
    .createServer(async (req, res) => {
      const data = await body(req)
      log(`agent socket ${req.method} ${req.url} ${data.toString()}`)
      // 204, as jam-studio-agent's socket answers (internal/agentrun/agentsock.go).
      res.writeHead(204)
      res.end()
    })
    .listen(socketPath)
}
