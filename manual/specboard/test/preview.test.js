import assert from 'node:assert/strict'
import { EventEmitter } from 'node:events'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { test } from 'node:test'
import { prune } from '../src/preview.js'
import { createApp } from '../src/server.js'
import * as requests from '../src/requests.js'
import { load as loadUI } from '../src/ui.js'
import { fixture, hash } from './fixture.js'

const ARCH = 'metafore/books/architecture'

// serve opens COV-1 on a server.
async function serve (t, options = {}) {
  const { root } = fixture(t)
  const app = await createApp({ root, log: () => {}, bundle: async () => 'bundle', checkpoints: { sweep: 3_600_000 }, options })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body) => {
    const res = await fetch(base + path, { method, headers: { 'content-type': 'application/json' }, body: body && JSON.stringify(body) })
    return { status: res.status, body: await res.json().catch(() => null) }
  }
  await call('POST', '/api/requests/COV-1/open', {})
  return { root, app, base, call, wt: requests.worktree(root, 'COV-1') }
}

const render = async (call, file, more = {}) => (await call('POST', '/api/requests/COV-1/render', { file, ...more })).body

test('a page renders through the book build with the request applied: links in red and counted, its URL', { timeout: 60_000 }, async (t) => {
  const { base, call } = await serve(t)
  const out = await render(call, 'architecture/INDEX.md')
  assert.equal(out.title, 'Index')
  assert.equal(out.url, '/architecture/COV-1/INDEX.html')
  assert.equal(out.diagrams, 'draft')
  assert.equal(out.mermaid, false)
  assert.match(out.html, /<h1 id="index" data-place="p:\d+-\d+">/)
  assert.match(out.html, /<a href="manual\.html">Manual<\/a>/)
  assert.match(out.html, /<a href="manual\.html#steps">/)
  // A link that names no page, or no section, shows red, and is counted.
  assert.match(out.html, /<a href="gone\.md" class="unresolved">/)
  assert.match(out.html, /<a href="manual\.html#nowhere" class="unresolved">/)
  assert.equal(out.unresolved, 2)
  assert.match(out.html, /<img src="images\/pic\.png" alt="A picture">/)
  // The page's links and images resolve under its URL.
  assert.deepEqual((await call('GET', '/api/requests/COV-1/page-at?url=%2Farchitecture%2FCOV-1%2Fusage%2Fserve.html')).body, { file: 'architecture/usage/serve.md' })
  assert.deepEqual((await call('GET', '/api/requests/COV-1/page-at?url=%2Farchitecture%2FCOV-1%2Fnope.html')).body, { file: null })
  const img = await fetch(`${base}/site/COV-1/architecture/COV-1/images/pic.png`)
  assert.equal(img.headers.get('content-type'), 'image/png')
  assert.equal(await img.text(), 'png\n')
  assert.equal((await fetch(`${base}/site/COV-1/architecture/COV-1/INDEX.html`)).status, 404)
})

test('the request\'s new pages and images resolve: a link to a page it adds, and an image in its directory', { timeout: 60_000 }, async (t) => {
  const { call, wt, base, app } = await serve(t)
  const dir = join(wt, 'metafore/requests/COV-1/architecture')
  mkdirSync(join(dir, 'images'), { recursive: true })
  writeFileSync(join(dir, 'brand-new.md'), '---\n---\n# Brand new\n\n![A shot](images/shot.png)\n')
  writeFileSync(join(dir, 'images/shot.png'), 'shot\n')
  writeFileSync(join(wt, ARCH, 'manual.md'), '---\nsummary: The manual.\n---\n# Manual\n\n## Steps\n\nFirst :mf-change[one]{req=COV-1 id=1} step. See :mf-insert{req=COV-1 id=2}.\n')
  writeFileSync(join(wt, 'metafore/requests/COV-1/request.yml'), `title: One step
changelog: The manual counts its steps
slots:
  1:
    anchored: ${hash('one')}
    text: two
  2:
    text: "[](brand-new.md)"
`)
  const catalog = await app.preview.catalog('COV-1')
  await catalog.sync()
  const out = await render(call, 'architecture/manual.md')
  assert.match(out.html, /<ins class="overlay-new" data-req="COV-1" title="COV-1: One step" data-place="s:COV-1\/2:0-16"><a href="brand-new\.html">Brand new<\/a><\/ins>/)
  assert.equal(out.unresolved, 0)
  const added = await render(call, 'architecture/brand-new.md')
  assert.equal(added.title, 'Brand new')
  // A page the request adds is its own text: its places are its file's.
  assert.deepEqual([added.source, added.added], ['metafore/requests/COV-1/architecture/brand-new.md', 'COV-1'])
  assert.match(added.html, /<h1 id="brand-new" data-place="p:8-19">/)
  assert.match(added.html, /<img src="images\/shot\.png" alt="A shot">/)
  assert.equal(await (await fetch(`${base}/site/COV-1/architecture/COV-1/images/shot.png`)).text(), 'shot\n')
  const tree = (await call('GET', '/api/requests/COV-1/tree')).body
  assert.deepEqual(tree.changes.added, ['architecture/brand-new.md'])
})

test('a request left out renders as-is and says why before the page', { timeout: 60_000 }, async (t) => {
  const { call, wt, app } = await serve(t)
  writeFileSync(join(wt, 'metafore/requests/COV-1/request.yml'), 'title: One step\nchangelog: The manual counts its steps\nslots:\n  1:\n    bogus: 1\n')
  await (await app.preview.catalog('COV-1')).sync()
  const out = await render(call, 'architecture/manual.md')
  assert.match(out.left, /^COV-1 renders as-is: it has format errors/)
  assert.match(out.html, /First one step\./)
})

test('a page of a book whose book.yml does not parse says so', { timeout: 60_000 }, async (t) => {
  const { call, wt, app } = await serve(t)
  writeFileSync(join(wt, ARCH, 'book.yml'), 'name: architecture\nnav: [nav.md\n')
  await (await app.preview.catalog('COV-1')).sync()
  const out = await call('POST', '/api/requests/COV-1/render', { file: 'architecture/INDEX.md' })
  assert.equal(out.status, 422)
  assert.match(out.body.error, /^architecture\/book\.yml: /)
  assert.equal((await call('POST', '/api/requests/COV-1/render', { file: 'help/index.md' })).status, 200)
})

test('a page\'s mermaid fence is a draft until asked for, then renders after the worker warms it', { timeout: 60_000 }, async (t) => {
  const jobs = []
  const worker = () => {
    const w = new EventEmitter()
    w.unref = () => {}
    w.terminate = () => {}
    w.postMessage = (job) => {
      jobs.push(job)
      setImmediate(() => w.emit('message', { id: job.id }))
    }
    return w
  }
  const { call } = await serve(t, { preview: { worker } })
  const draft = await render(call, 'architecture/manual-diagrams.md')
  assert.equal(draft.diagrams, 'draft')
  assert.equal(draft.mermaid, true)
  assert.match(draft.html, /<code class="language-diagram">graph LR; A--&#x3E;B\n<\/code>|<code class="language-diagram">graph LR; A-->B\n<\/code>/)
  assert.equal(jobs.length, 0)
  const drawn = await render(call, 'architecture/manual-diagrams.md', { diagrams: true })
  assert.equal(drawn.diagrams, 'rendered')
  assert.deepEqual(jobs.map(({ path, text }) => ({ path, text })), [{ path: 'manual-diagrams.md', text: '---\n---\n# Diagrams\n\n```mermaid alt="A to B"\ngraph LR; A-->B\n```\n' }])
  assert.ok(jobs[0].titles.has('COV-1'))
  assert.doesNotMatch(drawn.html, /language-diagram/)
  // A page with no fence asks the worker for nothing.
  await render(call, 'architecture/INDEX.md', { diagrams: true })
  assert.equal(jobs.length, 1)
})

test('the diagram worker renders a page with the book build', async (t) => {
  const { root } = fixture(t)
  await requests.open(root, 'COV-1')
  const { Worker } = await import('node:worker_threads')
  const w = new Worker(new URL('../src/diagram-worker.js', import.meta.url), { workerData: {} })
  t.after(() => w.terminate())
  const ask = (job) => new Promise((resolve) => { w.once('message', resolve); w.postMessage(job) })
  const dir = join(requests.worktree(root, 'COV-1'), ARCH)
  assert.deepEqual(await ask({ id: 1, dir, path: 'manual-diagrams.md', text: '---\n---\n# D\n', titles: new Map() }), { id: 1 })
  assert.match((await ask({ id: 2, dir, path: 'nope.md', text: '', titles: new Map() })).error, /not a page/)
})

test('prune keeps the rendered diagrams a page shows and the newest', () => {
  const files = new Map(['a.png', '_diagrams/1.svg', '_diagrams/2.svg', '_diagrams/3.svg'].map((k) => [k, {}]))
  prune(files, '<img src="_diagrams/1.svg">', 1)
  assert.deepEqual([...files.keys()], ['a.png', '_diagrams/1.svg', '_diagrams/3.svg'])
})

test('the preview\'s styles are the book build\'s ui/ files', (t) => {
  const tmp = mkdtempSync(join(tmpdir(), 'specboard-ui-'))
  t.after(() => rmSync(tmp, { recursive: true, force: true }))
  const logs = []
  assert.equal(loadUI(tmp, (m) => logs.push(m), join(tmp, 'none')).has('markdown/book.css'), false)
  assert.ok(logs.some((m) => /the preview lacks the books' styles/.test(m)))
  mkdirSync(join(tmp, 'ui'))
  writeFileSync(join(tmp, 'ui', 'book.css'), 'main{}')
  assert.equal(loadUI(tmp, () => {}, join(tmp, 'ui')).get('markdown/book.css').toString(), 'main{}')
})
