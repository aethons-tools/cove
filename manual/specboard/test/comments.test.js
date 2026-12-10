import assert from 'node:assert/strict'
import { execFile } from 'node:child_process'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { setTimeout as sleep } from 'node:timers/promises'
import { promisify } from 'node:util'
import * as decoding from 'lib0/decoding'
import WS from 'ws'
import { WebsocketProvider } from 'y-websocket'
import * as Y from 'yjs'
import * as comments from '../src/comments.js'
import { commentsFile } from '../src/checkpoints.js'
import { MESSAGE } from '../src/cosync.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'
import { fixture, git } from './fixture.js'

const FILE = 'manual/modules/ROOT/pages/inbox/boards.adoc'
const TEXT = '= Boards\n\nA board is a whiteboard.\nIt has cards.\n\n== Cards\n\nA card holds a note.\n'
const BIN = new URL('../bin/specboard.js', import.meta.url).pathname

async function serve (t) {
  const { root } = fixture(t)
  await topics.open(root, { topic: 'board', title: 'Board', to: 'user:ana' }, { log: () => {} })
  const wt = topics.worktree(root, 'board')
  writeFileSync(join(wt, FILE), TEXT)
  git(wt, 'commit', '--quiet', '-am', 'boards')
  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => 'bundle', options: { cosync: { delay: 50 } } })
  const posts = []
  app.post = async (to, text) => { posts.push({ to, text }) }
  const server = await app.listen(0)
  const port = server.address().port
  const editors = []
  t.after(async () => {
    for (const e of editors) {
      e.provider.destroy()
      e.doc.destroy()
    }
    await app.cosync.close()
    server.close()
  })
  // editor is a browser's side: a Yjs document synced as user, and its epoch.
  const editor = async (user) => {
    const doc = new Y.Doc()
    const as = class extends WS { constructor (url, protocols) { super(url, protocols, { headers: { 'x-jam-user': user } }) } }
    const provider = new WebsocketProvider(`ws://127.0.0.1:${port}/sync`, `board/${FILE}`, doc, { WebSocketPolyfill: as, disableBc: true })
    const e = { doc, text: doc.getText('text'), provider, epoch: null }
    provider.messageHandlers[MESSAGE.epoch] = (_, dec) => { e.epoch = decoding.readVarString(dec) }
    provider.messageHandlers[MESSAGE.saved] = () => {}
    editors.push(e)
    await until(() => provider.synced && e.epoch)
    return e
  }
  const call = async (method, path, body, headers = {}) => {
    const res = await fetch(`http://127.0.0.1:${port}${path}`, { method, headers: { 'content-type': 'application/json', ...headers }, body: body && JSON.stringify(body) })
    return { status: res.status, body: await res.json().catch(() => null) }
  }
  // comment comments as the editor's user on lines from..to of its text.
  const comment = (e, user, from, to, text) => {
    const s = e.text.toString()
    const starts = [0, ...[...s.matchAll(/\n/g)].map((m) => m.index + 1)]
    const end = to < starts.length ? starts[to] - 1 : s.length
    return call('POST', '/api/topics/board/comments', {
      file: FILE,
      epoch: e.epoch,
      start: Y.relativePositionToJSON(Y.createRelativePositionFromTypeIndex(e.text, starts[from - 1])),
      end: Y.relativePositionToJSON(Y.createRelativePositionFromTypeIndex(e.text, end, -1)),
      text,
    }, { 'x-jam-user': user })
  }
  return { root, wt, app, port, posts, editor, call, comment }
}

async function until (ok, ms = 5000) {
  const end = Date.now() + ms
  while (!(await ok())) {
    if (Date.now() > end) throw new Error(`timed out waiting for ${ok}`)
    await sleep(10)
  }
}

const stored = (root) => JSON.parse(readFileSync(commentsFile(root, 'board'), 'utf8'))

const pending = async (root) => {
  try {
    const { stdout } = await promisify(execFile)('node', [BIN, 'pending', '--root', root])
    return { code: 0, out: stdout }
  } catch (err) {
    return { code: err.code, out: err.stdout + err.stderr }
  }
}

test('a comment is stored with its lines, posts once, and moves with edits above it', async (t) => {
  const { root, wt, posts, editor, comment } = await serve(t)
  const ana = await editor('ana')
  const out = await comment(ana, 'ana', 3, 4, 'Say what a card is first?')
  assert.equal(out.status, 200)
  assert.equal(out.body.error, null)
  assert.deepEqual(posts, [{ to: 'user:ana', text: `ana on ${FILE}:3-4: Say what a card is first?` }])
  let c = stored(root).comments[0]
  assert.deepEqual([c.id, c.by, c.from, c.to, c.quote, c.resolved], ['c1', 'ana', 3, 4, 'A board is a whiteboard.\nIt has cards.', null])

  // Someone types two lines above it: it moves down two.
  const bo = await editor('bo')
  bo.text.insert(0, '// Bo\n// again\n')
  await until(() => stored(root).comments[0].from === 5)
  c = stored(root).comments[0]
  assert.deepEqual([c.from, c.to], [5, 6])

  // Typing inside it keeps its lines; a line typed just below stays outside.
  const i = bo.text.toString().indexOf('It has cards.') + 'It has cards.'.length
  bo.text.insert(i, ' Many.\nNew line.')
  await until(() => stored(root).comments[0].quote.includes('Many'))
  c = stored(root).comments[0]
  assert.deepEqual([c.from, c.to, c.quote], [5, 6, 'A board is a whiteboard.\nIt has cards. Many.'])

  // The session edits the file on disk above it: it moves up.
  await until(() => readFileSync(join(wt, FILE), 'utf8').includes('// again'))
  writeFileSync(join(wt, FILE), readFileSync(join(wt, FILE), 'utf8').replace('// Bo\n// again\n', ''))
  await until(() => stored(root).comments[0].from === 3)
  assert.equal(stored(root).comments[0].to, 4)

  // It posted once.
  assert.equal(posts.length, 1)
})

test('a page loaded again finds its comments by their text, nearest their old lines', async (t) => {
  const { root } = fixture(t)
  await topics.open(root, { topic: 'board', title: 'Board' }, { log: () => {} })
  mkdirSync(join(root, '.specboard/comments'), { recursive: true })
  const old = (id, from, to, quote) => ({ id, n: Number(id.slice(1)), file: FILE, epoch: 'gone', start: {}, end: {}, from, to, quote, by: 'ana', text: 'x', resolved: null, replies: [] })
  writeFileSync(commentsFile(root, 'board'), JSON.stringify({
    next: 4,
    comments: [
      old('c1', 2, 2, 'Note.'), // "Note." twice now: the one nearest line 2
      old('c2', 3, 4, 'Gone text.\nGone too.'), // not found: its old lines
      { ...old('c3', 1, 1, 'Other.'), file: 'manual/other.adoc' }, // another page: untouched
    ],
  }))
  const doc = new Y.Doc()
  const text = doc.getText('text')
  text.insert(0, '= T\n\nNew.\nNote.\n\nMore.\n\nNote.\n')
  const page = { topic: 'board', file: FILE, doc, text, epoch: 'e2' }
  const cm = comments.create({ root, post: async () => {}, log: () => {} })
  await cm.follow(page)
  const [c1, c2, c3] = stored(root).comments
  assert.deepEqual([c1.from, c1.to, c1.epoch, c1.quote], [4, 4, 'e2', 'Note.'])
  assert.deepEqual([c2.from, c2.to, c2.quote], [3, 4, 'New.\nNote.'])
  assert.deepEqual([c3.epoch, c3.from], ['gone', 1])

  // Anchored now: an edit above moves them.
  text.insert(0, '// x\n')
  await until(() => stored(root).comments[0].from === 5)
  assert.equal(stored(root).comments[1].from, 4)
  doc.destroy()
})

test('replies thread under a comment; the session replies and resolves without posting', async (t) => {
  const { root, posts, editor, comment, call } = await serve(t)
  const ana = await editor('ana')
  await comment(ana, 'ana', 6, 6, 'Rename?')
  assert.equal((await comment(ana, 'ana', 6, 6, '  ')).status, 400)
  assert.equal((await call('POST', '/api/topics/board/comments', { file: FILE, epoch: 'old', start: {}, end: {}, text: 'x' }, { 'x-jam-user': 'ana' })).status, 409)

  assert.equal((await call('POST', '/api/topics/board/comments/c1/replies', { text: 'Or keep it.' }, { 'x-jam-user': 'bo' })).status, 200)
  // The session's reply: from loopback with x-specboard-by, no X-Jam-User.
  assert.equal((await call('POST', '/api/topics/board/comments/c1/replies', { text: 'Renamed.' }, { 'x-specboard-by': 'session' })).status, 200)
  // A viewer through the preview can't pass for the session.
  await call('POST', '/api/topics/board/comments/c1/replies', { text: 'Me too.' }, { 'x-specboard-by': 'session', 'x-jam-user': 'cy' })
  assert.equal((await call('POST', '/api/topics/board/comments/c9/replies', { text: 'x' }, { 'x-jam-user': 'bo' })).status, 404)
  assert.equal((await call('POST', '/api/topics/board/comments/c1/resolve', {}, { 'x-jam-user': 'ana' })).status, 200)

  assert.deepEqual(posts.map((p) => p.text), [
    `ana on ${FILE}:6: Rename?`,
    `bo on ${FILE}:6: Or keep it.`,
    `cy on ${FILE}:6: Me too.`,
  ])
  const [c] = stored(root).comments
  assert.deepEqual(c.replies.map((r) => [r.n, r.by, r.text, !!r.session]), [[2, 'bo', 'Or keep it.', false], [3, 'session', 'Renamed.', true], [4, 'cy', 'Me too.', false]])
  assert.equal(c.resolved.by, 'ana')
  assert.equal((await call('GET', `/api/topics/board/comments?file=${encodeURIComponent(FILE)}`)).body.comments.length, 1)
  assert.equal((await call('GET', '/api/topics/board/comments?file=other.adoc')).body.comments.length, 0)
})

test('a failed post is reported, not retried, and pending still lists the comment', async (t) => {
  const { root, app, editor, comment } = await serve(t)
  let tries = 0
  app.post = async () => { tries++; throw new Error('status 502') }
  const ana = await editor('ana')
  const out = await comment(ana, 'ana', 1, 1, 'Title?')
  assert.equal(out.status, 200)
  assert.match(out.body.error, /posting to user:ana: status 502/)
  assert.equal(tries, 1)
  assert.match((await pending(root)).out, /board c1: ana on .*:1: Title\?/)
})

test('pending lists what is new until the session marks it seen, with the commit it last saw', async (t) => {
  const { root, wt, editor, comment, call } = await serve(t)
  assert.deepEqual(await pending(root), { code: 1, out: '' })

  const ana = await editor('ana')
  await comment(ana, 'ana', 3, 4, 'Say  what\na card is.')
  await call('POST', '/api/topics/board/comments/c1/replies', { text: 'On it.' }, { 'x-specboard-by': 'session' })
  const base = git(wt, 'merge-base', 'HEAD', 'origin/goal').slice(0, 12)
  let p = await pending(root)
  assert.equal(p.code, 0)
  assert.deepEqual(p.out.trim().split('\n'), [
    `board c1: ana on ${FILE}:3-4: Say what a card is.`,
    `board: the session last saw ${base} (what changed since: git -C ${wt} diff ${base}); answer with just specboard reply board <id> <text>, then run just specboard seen board 1`,
  ])
  // Listing it doesn't mark it seen.
  assert.equal((await pending(root)).code, 0)

  // A reply that comes after the list stays new when the list is marked seen.
  await call('POST', '/api/topics/board/comments/c1/replies', { text: 'Thanks.' }, { 'x-jam-user': 'bo' })
  const { stdout } = await promisify(execFile)('node', [BIN, 'seen', 'board', '1', '--root', root])
  const head = git(wt, 'rev-parse', 'HEAD').slice(0, 12)
  assert.match(stdout, new RegExp(`up to 1 are seen, at ${head}`))
  p = await pending(root)
  assert.equal(p.code, 0)
  assert.deepEqual(p.out.trim().split('\n'), [
    `board c1 (a reply): bo on ${FILE}:3-4: Thanks.`,
    `board: the session last saw ${head} (what changed since: git -C ${wt} diff ${head}); answer with just specboard reply board <id> <text>, then run just specboard seen board 3`,
  ])
  await comments.seen(root, 'board')
  assert.deepEqual(await pending(root), { code: 1, out: '' })
  await assert.rejects(comments.seen(root, 'nope'), /no open topic nope/)
})

test('the session replies and resolves from the command line through the server', async (t) => {
  const { root, editor, comment } = await serve(t)
  const ana = await editor('ana')
  await comment(ana, 'ana', 1, 1, 'Title?')
  const run = (...args) => promisify(execFile)('node', [BIN, ...args, '--root', root])
  assert.match((await run('reply', 'board', 'c1', 'Kept', 'it.')).stdout, /replied to board c1/)
  assert.match((await run('resolve', 'board', 'c1')).stdout, /resolved board c1/)
  const [c] = stored(root).comments
  assert.deepEqual(c.replies.map((r) => [r.by, r.text, r.session]), [['session', 'Kept it.', true]])
  assert.equal(c.resolved.by, 'session')
  await assert.rejects(run('reply', 'board', 'c7', 'x'), /no comment c7/)
})
