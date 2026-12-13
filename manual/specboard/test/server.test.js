import assert from 'node:assert/strict'
import { existsSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { createApp } from '../src/server.js'
import * as requests from '../src/requests.js'
import { fixture, git } from './fixture.js'

async function serve (t, fx = fixture(t)) {
  const app = await createApp({ root: fx.root, log: () => {}, bundle: async () => 'bundle', checkpoints: { sweep: 3_600_000 } })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body, headers = {}) => {
    const res = await fetch(base + path, { method, headers: { 'content-type': 'application/json', ...headers }, body: body && JSON.stringify(body) })
    return { status: res.status, body: await res.json().catch(() => null) }
  }
  return { ...fx, app, server, base, call }
}

test('the server listens on loopback and names the viewer from X-Jam-User', async (t) => {
  const { server, call } = await serve(t)
  assert.equal(server.address().address, '127.0.0.1')
  assert.equal((await call('GET', '/api/me', null, { 'X-Jam-User': 'ana' })).body.name, 'ana')
  assert.equal((await call('GET', '/api/me')).body.name, 'unknown')
})

test('only the board and the Jam UI origins may frame it, and the screen hears those origins', async (t) => {
  const { base, call } = await serve(t)
  const ui = { 'X-Jam-UI-Origins': 'https://jam.example http://localhost:8090' }
  const csp = async (path, headers = {}) => (await fetch(base + path, { headers })).headers.get('content-security-policy')
  assert.equal(await csp('/', ui), "frame-ancestors 'self' https://jam.example http://localhost:8090")
  assert.equal(await csp('/nope', ui), "frame-ancestors 'self' https://jam.example http://localhost:8090")
  assert.deepEqual((await call('GET', '/api/me', null, { ...ui, 'X-Jam-User': 'ana' })).body, { name: 'ana', origins: ['https://jam.example', 'http://localhost:8090'] })
  // Without the header, or with what isn't an origin, only the board itself.
  assert.equal(await csp('/'), "frame-ancestors 'self'")
  assert.equal(await csp('/', { 'X-Jam-UI-Origins': "https://jam.example/x 'unsafe-inline'; script-src * *" }), "frame-ancestors 'self'")
  assert.deepEqual((await call('GET', '/api/me')).body, { name: 'unknown', origins: [] })
})

test('New request, Open and Close: a request opens from main and from its branch', async (t) => {
  const { root, call } = await serve(t)
  assert.deepEqual((await call('GET', '/api/requests/available')).body.requests, [{ id: 'COV-1', main: true, branch: false, open: false }])
  const made = await call('POST', '/api/requests', { id: 'COV-700', title: 'Board', changelog: 'A board' })
  assert.equal(made.status, 200, JSON.stringify(made.body))
  assert.deepEqual([made.body.id, made.body.branch, made.body.created], ['COV-700', 'manual/request-COV-700', true])
  assert.match((await call('POST', '/api/requests', { id: 'COV-1', title: 'x', changelog: 'y' })).body.error, /already a request, on main/)

  const fromMain = await call('POST', '/api/requests/COV-1/open', {})
  assert.equal(fromMain.status, 200, JSON.stringify(fromMain.body))
  assert.deepEqual((await call('GET', '/api/requests')).body.requests.map((r) => [r.id, r.title]), [['COV-1', 'One step'], ['COV-700', 'Board']])
  assert.equal((await call('POST', '/api/requests/COV-1/open', {})).status, 400)

  // Closed with edits not committed, it asks; forced, it goes, keeping its branch.
  writeFileSync(join(requests.worktree(root, 'COV-1'), 'README'), 'edited\n')
  assert.equal((await call('POST', '/api/requests/COV-1/close', {})).status, 409)
  assert.equal((await call('POST', '/api/requests/COV-1/close', { force: true })).status, 200)
  assert.equal(existsSync(requests.worktree(root, 'COV-1')), false)
  git(root, 'push', '--quiet', 'origin', 'manual/request-COV-1')
  const fromBranch = await call('POST', '/api/requests/COV-1/open', {})
  assert.equal(fromBranch.status, 200, JSON.stringify(fromBranch.body))
  assert.deepEqual((await call('GET', '/api/requests/available')).body.requests.find((r) => r.id === 'COV-1'), { id: 'COV-1', main: true, branch: true, open: true })
})

test('the request routes refuse unknown requests and bad bodies', async (t) => {
  const { server, call } = await serve(t)
  await call('POST', '/api/requests/COV-1/open', {})
  assert.equal((await call('GET', '/api/requests/nope/tree')).status, 404)
  assert.equal((await call('GET', '/api/requests/..%2F..%2Fetc/tree')).status, 404)
  assert.equal((await call('POST', '/api/requests', { id: 'Bad Id', title: 'x', changelog: 'y' })).status, 400)
  assert.equal((await call('POST', '/api/requests', null)).status, 400)
  const raw = await fetch(new URL('/api/requests', `http://127.0.0.1:${server.address().port}`), { method: 'POST', body: 'null' })
  assert.deepEqual([raw.status, await raw.json()], [400, { error: 'the body is not a JSON object' }])
  assert.equal((await call('GET', '/files/COV-1/architecture/attachments/%E0')).status, 400)
  assert.equal((await call('GET', '/files/COV-1/architecture/attachments/none.html')).status, 404)
  // The routes of the board before requests are gone.
  for (const [m, p] of [['GET', '/api/topics'], ['POST', '/api/requests/COV-1/propose'], ['GET', '/api/requests/COV-1/comments']]) {
    assert.equal((await call(m, p, m === 'POST' ? {} : null)).status, 404, p)
  }
})

test('a request renders applied: its tree, its changes marked with their places, and its prototypes', { timeout: 60_000 }, async (t) => {
  const { call, base } = await serve(t)
  await call('POST', '/api/requests/COV-1/open', {})
  const tree = (await call('GET', '/api/requests/COV-1/tree')).body
  assert.deepEqual([tree.title, tree.changelog], ['One step', 'The manual counts its steps'])
  assert.deepEqual(tree.changes, { changed: ['architecture/manual.md'], added: [], removed: [] })
  assert.deepEqual(tree.books.map((b) => b.book), ['architecture', 'help'])
  const manual = tree.books[0].items.find((it) => it.file === 'architecture/manual.md')
  assert.deepEqual([manual.label, manual.flag], ['The manual', 'changed'])

  const page = (await call('POST', '/api/requests/COV-1/render', { file: 'architecture/manual.md' })).body
  assert.equal(page.left, null)
  // The old text in a <del>, the new in an <ins>, both with the slot's place.
  assert.match(page.html, /<del class="overlay-was" data-req="COV-1" data-place="s:COV-1\/1:0-3"><span data-place="p:\d+-\d+">one<\/span><\/del><ins class="overlay-new" data-req="COV-1" title="COV-1: One step" data-place="s:COV-1\/1:0-3"><span data-place="s:COV-1\/1:0-3">two<\/span><\/ins>/)
  assert.deepEqual([page.source, page.sources['s:COV-1/1'], page.added], ['metafore/books/architecture/manual.md', 'two', null])
  assert.match(page.sources.p, /First :mf-change\[one\]\{req=COV-1 id=1\} step/)
  assert.equal(page.url, '/architecture/COV-1/manual.html')
  assert.equal((await call('POST', '/api/requests/COV-1/render', { file: 'architecture/none.md' })).status, 404)

  // A prototype is served as is, in an origin of its own; an image by its site URL.
  assert.deepEqual(tree.books[0].attachments, { '': ['proto.html'], usage: ['serve.html'] })
  const proto = await fetch(`${base}/files/COV-1/architecture/attachments/proto.html`)
  assert.equal(await proto.text(), '<p>proto</p>\n')
  assert.equal(proto.headers.get('content-security-policy'), "frame-ancestors 'self', sandbox allow-scripts allow-forms allow-modals")
  const pic = await fetch(`${base}/site/COV-1/architecture/COV-1/images/pic.png`)
  assert.deepEqual([pic.status, await pic.text()], [200, 'png\n'])
  assert.deepEqual((await call('GET', `/api/requests/COV-1/page-at?url=${encodeURIComponent('/architecture/COV-1/INDEX.html')}`)).body, { file: 'architecture/INDEX.md' })
})
