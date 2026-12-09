import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { createServer } from 'node:http'
import { join } from 'node:path'
import { test } from 'node:test'
import { post } from '../src/jam.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'
import { fixture } from './fixture.js'

async function serve (t) {
  const { root } = fixture(t)
  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => 'bundle' })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body, headers = {}) => {
    const res = await fetch(base + path, { method, headers: { 'content-type': 'application/json', ...headers }, body: body && JSON.stringify(body) })
    return { status: res.status, body: await res.json().catch(() => null) }
  }
  return { root, server, call }
}

test('the server listens on loopback and names the viewer from X-Jam-User', async (t) => {
  const { server, call } = await serve(t)
  assert.equal(server.address().address, '127.0.0.1')
  assert.deepEqual((await call('GET', '/api/me', null, { 'X-Jam-User': 'ana' })).body, { name: 'ana' })
  assert.deepEqual((await call('GET', '/api/me')).body, { name: 'unknown' })
})

test('a topic opens, and a page loads, saves to the worktree, and is created and removed', async (t) => {
  const { root, call } = await serve(t)
  const created = await call('POST', '/api/topics', { topic: 'board', title: 'Board' })
  assert.equal(created.status, 200)
  assert.deepEqual((await call('GET', '/api/topics')).body.topics.map((r) => r.topic), ['board'])
  const wt = topics.worktree(root, 'board')

  const file = 'manual/modules/ROOT/pages/inbox/boards.adoc'
  const q = `?file=${encodeURIComponent(file)}`
  assert.deepEqual((await call('GET', `/api/topics/board/page${q}`)).body, { file, text: '= Boards\n' })
  assert.equal((await call('PUT', `/api/topics/board/page${q}`, { text: '= Boards\n\nEdited.\n' })).status, 200)
  assert.equal(readFileSync(join(wt, file), 'utf8'), '= Boards\n\nEdited.\n')

  const added = await call('POST', '/api/topics/board/pages', { book: 'manual', module: 'ROOT', path: 'inbox/new.adoc', title: 'New' })
  assert.deepEqual(added.body, { file: 'manual/modules/ROOT/pages/inbox/new.adoc' })
  assert.match(readFileSync(join(wt, 'manual/modules/ROOT/nav.adoc'), 'utf8'), /xref:inbox\/new\.adoc\[\]/)
  const tree = (await call('GET', '/api/topics/board/tree')).body.books
  assert.ok(tree[0].items.some((it) => it.file === added.body.file))

  assert.equal((await call('DELETE', `/api/topics/board/page?file=${encodeURIComponent(added.body.file)}`)).status, 200)
  assert.doesNotMatch(readFileSync(join(wt, 'manual/modules/ROOT/nav.adoc'), 'utf8'), /new\.adoc/)

  assert.equal((await call('POST', '/api/topics/board/close', {})).status, 409)
  assert.equal((await call('POST', '/api/topics/board/close', { force: true })).status, 200)
  assert.deepEqual((await call('GET', '/api/topics')).body.topics, [])
})

test('the page routes refuse files outside the books and unknown topics', async (t) => {
  const { server, call } = await serve(t)
  await call('POST', '/api/topics', { topic: 'board', title: 'Board' })
  assert.equal((await call('GET', `/api/topics/board/page?file=${encodeURIComponent('../../../etc/passwd')}`)).status, 400)
  assert.equal((await call('PUT', `/api/topics/board/page?file=justfile`, { text: 'x' })).status, 400)
  assert.equal((await call('GET', '/api/topics/nope/tree')).status, 404)
  assert.equal((await call('GET', '/api/topics/..%2F..%2Fetc/tree')).status, 404)
  assert.equal((await call('POST', '/api/topics', { topic: 'Bad Name', title: 'x' })).status, 400)
  assert.equal((await call('POST', '/api/topics', null)).status, 400)
  const raw = await fetch(new URL('/api/topics', `http://127.0.0.1:${server.address().port}`), { method: 'POST', body: 'null' })
  assert.deepEqual([raw.status, await raw.json()], [400, { error: 'the body is not a JSON object' }])
  assert.equal((await call('GET', '/files/board/manual/modules/ROOT/attachments/%E0')).status, 400)
})

test('post sends to /squawks with the identity token', async (t) => {
  const got = []
  const jam = createServer(async (req, res) => {
    let body = ''
    for await (const c of req) body += c
    got.push({ method: req.method, url: req.url, auth: req.headers.authorization, body: JSON.parse(body) })
    res.writeHead(201, { 'content-type': 'application/json' })
    res.end('{"id":"sqk_1"}')
  })
  await new Promise((resolve) => jam.listen(0, '127.0.0.1', resolve))
  t.after(() => jam.close())
  const env = { JAM_RUNTIME_ADDR: `http://127.0.0.1:${jam.address().port}`, JAM_IDENTITY_TOKEN: 'tok' }
  assert.deepEqual(await post('user:ana', 'ana on a.adoc:3-4: hi', { env }), { id: 'sqk_1' })
  assert.deepEqual(got, [{ method: 'POST', url: '/squawks', auth: 'Bearer tok', body: { to: 'user:ana', body: 'ana on a.adoc:3-4: hi', content_type: 'text/plain' } }])
  await assert.rejects(post('user:ana', 'x', { env: { JAM_RUNTIME_ADDR: 'jam:443' } }), /JAM_IDENTITY_TOKEN/)
})
