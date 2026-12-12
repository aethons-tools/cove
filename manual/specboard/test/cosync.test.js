import assert from 'node:assert/strict'
import { existsSync, mkdirSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { setTimeout as sleep } from 'node:timers/promises'
import * as decoding from 'lib0/decoding'
import WS from 'ws'
import { WebsocketProvider } from 'y-websocket'
import * as Y from 'yjs'
import { MESSAGE } from '../src/cosync.js'
import { createApp } from '../src/server.js'
import * as requests from '../src/requests.js'
import { fixture, git, hash } from './fixture.js'

// A page the request adds, which co-editing types in.
const FILE = 'metafore/requests/COV-1/architecture/boards.md'

async function serve (t, options) {
  const { root, tmp, origin } = fixture(t)
  await requests.open(root, 'COV-1')
  mkdirSync(dirname(join(requests.worktree(root, 'COV-1'), FILE)), { recursive: true })
  writeFileSync(join(requests.worktree(root, 'COV-1'), FILE), '= Boards\n')
  const app = await createApp({ root, log: () => {}, bundle: async () => 'bundle', options })
  const server = await app.listen(0)
  const saved = []
  app.events.on('page-saved', (e) => saved.push(e))
  const base = `ws://127.0.0.1:${server.address().port}/sync`
  const editors = []
  t.after(async () => {
    for (const e of editors) {
      e.provider.destroy()
      e.doc.destroy()
    }
    await app.cosync.close()
    server.close()
  })
  // editor is a browser's side: a Yjs document synced as user.
  const editor = async (user, file = FILE) => {
    const doc = new Y.Doc()
    const as = class extends WS { constructor (url, protocols) { super(url, protocols, { headers: { 'x-jam-user': user } }) } }
    const provider = new WebsocketProvider(base, `COV-1/${file}`, doc, { WebSocketPolyfill: as, disableBc: true })
    // The server's own messages (src/cosync.js), which the screen reads.
    const epochs = []
    provider.messageHandlers[MESSAGE.epoch] = (_, dec) => epochs.push(decoding.readVarString(dec))
    provider.messageHandlers[MESSAGE.saved] = () => {}
    editors.push({ provider, doc })
    await until(() => provider.synced)
    return { doc, text: doc.getText('text'), provider, epochs }
  }
  return { app, server, tmp, origin, file: join(requests.worktree(root, 'COV-1'), FILE), editor, saved, base }
}

async function until (ok, ms = 5000) {
  const end = Date.now() + ms
  while (!ok()) {
    if (Date.now() > end) throw new Error(`timed out waiting for ${ok}`)
    await sleep(10)
  }
}

test('two editors converge, and the server writes the merged text 500 ms after the last edit', async (t) => {
  const { file, editor, saved } = await serve(t)
  const ana = await editor('ana')
  const bo = await editor('bo')
  assert.equal(ana.text.toString(), '= Boards\n')

  ana.text.insert(ana.text.length, '\nAna writes.\n')
  bo.text.insert(0, '// Bo\n')
  await until(() => ana.text.toString() === bo.text.toString() && ana.text.toString().includes('Ana') && ana.text.toString().includes('Bo'))
  assert.equal(ana.text.toString(), '// Bo\n= Boards\n\nAna writes.\n')

  await sleep(300)
  bo.text.insert(bo.text.length, 'More.\n')
  // 400 ms after the last edit, nothing is written yet.
  await sleep(400)
  assert.equal(readFileSync(file, 'utf8'), '= Boards\n')
  await until(() => readFileSync(file, 'utf8') !== '= Boards\n')
  assert.equal(readFileSync(file, 'utf8'), '// Bo\n= Boards\n\nAna writes.\nMore.\n')
  // One event for each editor since the last write, right after it.
  await until(() => saved.length === 2)
  assert.deepEqual(saved.map((e) => [e.id, e.files, e.by]).sort(), [['COV-1', [FILE], 'ana'], ['COV-1', [FILE], 'bo']])

  // The write leaves nothing else in the worktree.
  assert.deepEqual(readdirSync(dirname(file)).sort(), ['boards.md'])

  // The server's own write does not come back as an edit.
  await sleep(200)
  assert.equal(ana.text.toString(), '// Bo\n= Boards\n\nAna writes.\nMore.\n')
  assert.equal(saved.length, 2)
})

test('an edit on disk shows in every editor and merges with typing in flight', async (t) => {
  const { file, editor, saved } = await serve(t)
  writeFileSync(file, '= Boards\n\nA board is a whiteboard.\n')
  const ana = await editor('ana')
  const bo = await editor('bo')
  assert.equal(bo.text.toString(), '= Boards\n\nA board is a whiteboard.\n')

  // Ana types on the line the session is about to change; the server has
  // not written it yet when the session writes its own edit of the file.
  ana.text.insert('= Boards\n\nA board is a whiteboard'.length, ' for two')
  ana.text.insert(ana.text.length, '\nAna writes.\n')
  writeFileSync(file, '= Boards\n:page-id: boards\n\nThe board is a whiteboard.\n')

  const want = '= Boards\n:page-id: boards\n\nThe board is a whiteboard for two.\n\nAna writes.\n'
  await until(() => ana.text.toString() === want && bo.text.toString() === want)
  assert.ok(saved.some((e) => e.by === 'session'))
  await until(() => readFileSync(file, 'utf8') === want)

  // Another session edit, after the server's write: nothing is lost.
  writeFileSync(file, want.replace('Ana writes', 'Ana wrote'))
  await until(() => bo.text.toString() === want.replace('Ana writes', 'Ana wrote'))
  assert.equal(ana.text.toString(), bo.text.toString())
})

test('an edit on disk made by renaming a new file over the page shows too', async (t) => {
  const { file, editor } = await serve(t)
  const ana = await editor('ana')
  writeFileSync(file + '.tmp', '= Boards\n\nRenamed in.\n')
  const { renameSync } = await import('node:fs')
  renameSync(file + '.tmp', file)
  await until(() => ana.text.toString() === '= Boards\n\nRenamed in.\n')
  ana.text.insert(ana.text.length, 'Then typed.\n')
  await until(() => readFileSync(file, 'utf8') === '= Boards\n\nRenamed in.\nThen typed.\n')
})

test('the sync route refuses pages that are not there, and a removed page closes its editors', async (t) => {
  const { app, file, editor, base } = await serve(t)
  const refused = async (path, headers = {}) => {
    const ws = new WS(`${base}/${path}`, { headers })
    return new Promise((resolve) => ws.on('unexpected-response', (_, res) => resolve(res.statusCode)).on('open', () => { ws.close(); resolve('open') }))
  }
  assert.equal(await refused('COV-1/metafore/requests/COV-1/architecture/none.md'), 404)
  assert.equal(await refused('nope/' + FILE), 404)
  assert.equal(await refused('COV-1/justfile'), 400)
  assert.equal(await refused('COV-1/metafore/requests/COV-2/request.yml'), 400)
  assert.equal(await refused('COV-1/..%2F..%2F..%2Fetc%2Fpasswd'), 400)
  // A page in the books may open: its awareness goes through it.
  assert.equal(await refused('COV-1/metafore/books/architecture/manual.md'), 'open')
  // A browser on another site may not; one on the server's own host may.
  assert.equal(await refused('COV-1/' + FILE, { origin: 'https://evil.example' }), 403)
  const ok = await refused('COV-1/' + FILE, { origin: `http://${new URL(base).host}` })
  assert.equal(ok, 'open')

  const ana = await editor('ana')
  const codes = []
  ana.provider.on('connection-close', (e) => codes.push(e?.code))
  await app.cosync.drop('COV-1', file)
  await until(() => codes.includes(4404))
})

test('a closed request closes its editors', async (t) => {
  const { editor, base } = await serve(t)
  const ana = await editor('ana')
  const codes = []
  ana.provider.on('connection-close', (e) => codes.push(e?.code))
  const res = await fetch(`http://${new URL(base).host}/api/requests/COV-1/close`, { method: 'POST', body: '{"force":true}' })
  assert.equal(res.status, 200)
  await until(() => codes.includes(4410))
})

test('two spellings of one page share its document', async (t) => {
  const { editor } = await serve(t)
  const ana = await editor('ana')
  const bo = await editor('bo', FILE.replace('architecture/', 'architecture//'))
  bo.text.insert(0, '// Bo\n')
  await until(() => ana.text.toString() === '// Bo\n= Boards\n')
})

test('a page whose file is gone is not written back until it returns', async (t) => {
  const { file, editor } = await serve(t)
  const ana = await editor('ana')
  rmSync(file)
  await sleep(100)
  ana.text.insert(ana.text.length, 'Typed.\n')
  await sleep(800)
  assert.equal(existsSync(file), false)
  writeFileSync(file, '= Boards, back\n')
  await until(() => ana.text.toString() === '= Boards, back\nTyped.\n')
  await until(() => readFileSync(file, 'utf8') === '= Boards, back\nTyped.\n')
})

test('a page loaded again has a new epoch, so editors start over', async (t) => {
  const { app, server, editor, base } = await serve(t)
  const ana = await editor('ana')
  const bo = await editor('bo')
  assert.equal(ana.epochs.length, 1)
  assert.deepEqual(bo.epochs, ana.epochs)
  // The server restarts on the same port.
  server.close()
  await app.cosync.close()
  const again = await createApp({ root: app.root, log: () => {}, bundle: async () => 'bundle' })
  const port = Number(new URL(base).port)
  t.after(() => again.cosync.close())
  await until(() => !ana.provider.wsconnected)
  const restarted = await again.listen(port)
  t.after(() => restarted.close())
  await until(() => ana.epochs.length === 2, 10000)
  assert.notEqual(ana.epochs[1], ana.epochs[0])
})

// slowOpen makes each page take 200 ms to load.
function slowOpen (app) {
  const open = app.cosync.open
  app.cosync.open = async (...args) => {
    const page = await open(...args)
    await sleep(200)
    return page
  }
}

test('an editor that leaves while its page loads lets the page go', async (t) => {
  const { app, base } = await serve(t, { cosync: { idle: 50 } })
  slowOpen(app)
  const ws = new WS(`${base}/COV-1/${FILE}`)
  await new Promise((resolve) => ws.on('open', resolve))
  ws.close()
  await until(() => app.cosync.loaded === 1)
  await until(() => app.cosync.loaded === 0)
})

test('a page removed while it loads closes its editor', async (t) => {
  const { app, file, base } = await serve(t)
  slowOpen(app)
  const ws = new WS(`${base}/COV-1/${FILE}`)
  const code = new Promise((resolve) => ws.on('close', resolve))
  await new Promise((resolve) => ws.on('open', resolve))
  await until(() => app.cosync.loaded === 1)
  await app.cosync.drop('COV-1', file)
  assert.equal(await code, 4404)
})

test('a checkpoint credits each co-editor and the session', async (t) => {
  const { app, file, editor } = await serve(t)
  const ana = await editor('ana')
  const bo = await editor('bo')
  ana.text.insert(ana.text.length, 'Ana.\n')
  bo.text.insert(0, '// Bo\n')
  await until(() => readFileSync(file, 'utf8').includes('Ana.') && readFileSync(file, 'utf8').includes('// Bo'))
  writeFileSync(file, readFileSync(file, 'utf8') + 'Session.\n')
  await until(() => ana.text.toString().includes('Session.'))
  await app.checkpointer.checkpoint('COV-1', { push: false })
  const message = git(join(file, '..'), 'log', '-1', '--format=%B')
  for (const name of ['ana', 'bo', 'session']) assert.match(message, new RegExp(`^Edited-by: ${name}$`, 'm'))
})

test('a merge from origin shows in the editors and is credited to no one', async (t) => {
  const { app, tmp, origin, file, editor } = await serve(t)
  const ana = await editor('ana')
  ana.text.insert(ana.text.length, 'Ana.\n')
  await until(() => readFileSync(file, 'utf8').includes('Ana.'))
  await app.checkpointer.checkpoint('COV-1')
  // Someone else pushes to the request's branch.
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', '-b', 'manual/request-COV-1', origin, other)
  writeFileSync(join(other, FILE), '// From origin\n' + readFileSync(join(other, FILE), 'utf8'))
  git(other, 'commit', '--quiet', '-am', 'elsewhere')
  git(other, 'push', '--quiet', 'origin', 'HEAD')
  ana.text.insert(ana.text.length, 'More.\n')
  await until(() => readFileSync(file, 'utf8').includes('More.'))
  await app.checkpointer.checkpoint('COV-1')
  await until(() => ana.text.toString().startsWith('// From origin\n'))
  ana.text.insert(ana.text.length, 'Last.\n')
  await until(() => readFileSync(file, 'utf8').includes('Last.'))
  await sleep(200)
  await app.checkpointer.checkpoint('COV-1', { push: false })
  assert.equal(git(join(file, '..'), 'log', '-1', '--format=%(trailers:key=Edited-by,valueonly)'), 'ana')
})

test('two editors co-edit a slot\'s text: the server writes it to request.yml with the request writer, and the session\'s edit merges', async (t) => {
  const { app, editor, saved, base } = await serve(t)
  const yml = join(requests.worktree(app.root, 'COV-1'), 'metafore/requests/COV-1/request.yml')
  const ana = await editor('ana', 'slot/1')
  const bo = await editor('bo', 'slot/1')
  assert.equal(ana.text.toString(), 'two')
  ana.text.insert(3, ' steps')
  bo.text.insert(0, 'Just ')
  await until(() => ana.text.toString() === 'Just two steps' && bo.text.toString() === 'Just two steps')
  await until(() => readFileSync(yml, 'utf8').includes('Just two steps'))
  assert.equal(readFileSync(yml, 'utf8'), `title: One step
changelog: The manual counts its steps
slots:
  1:
    anchored: ${hash('one')}
    text: |-
      Just two steps
`)
  await until(() => saved.filter((e) => e.files[0] === 'metafore/requests/COV-1/request.yml').length === 2)
  assert.deepEqual(saved.map((e) => e.by).sort(), ['ana', 'bo'])

  // The session edits request.yml: each slot's difference merges.
  writeFileSync(yml, readFileSync(yml, 'utf8').replace('Just two steps', 'Just two steps, then three'))
  await until(() => ana.text.toString() === 'Just two steps, then three' && bo.text.toString() === ana.text.toString())
  assert.ok(saved.some((e) => e.by === 'session'))

  // A slot that is gone from request.yml closes in every editor; one that
  // isn't there doesn't open.
  const codes = []
  ana.provider.on('connection-close', (e) => codes.push(e?.code))
  writeFileSync(yml, 'title: One step\nchangelog: The manual counts its steps\n')
  await until(() => codes.includes(4404))
  const ws = new WS(`${base}/COV-1/slot/9`)
  assert.equal(await new Promise((resolve) => ws.on('close', resolve)), 4404)
})
