import assert from 'node:assert/strict'
import { EventEmitter } from 'node:events'
import { mkdirSync, mkdtempSync, readFileSync, renameSync, rmSync, utimesSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { deflateRawSync } from 'node:zlib'
import { Catalog } from '../src/catalog.js'
import { imageName, prune } from '../src/preview.js'
import { bookbuild, logger, render, STANDARDS } from '../src/render.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'
import { load as loadUI, unzip } from '../src/ui.js'
import { MIXED, fixture } from './fixture.js'

const REPO = join(dirname(fileURLToPath(import.meta.url)), '..', '..', '..')
const FAKE_MMDC = join(STANDARDS, 'test', 'diagrams', 'fake-mmdc.js')
const INDEX = 'manual/modules/ROOT/pages/index.adoc'

async function topic (t) {
  const { root } = fixture(t)
  await topics.open(root, { topic: 'x', title: 'X' }, { log: () => {} })
  const wt = topics.worktree(root, 'x')
  const catalog = await new Catalog(wt).load()
  t.after(() => catalog.close())
  return { root, wt, catalog }
}

// until polls fn until it returns true, for what a file watcher does.
async function until (fn, ms = 3000) {
  for (const end = Date.now() + ms; Date.now() < end; await new Promise((resolve) => setTimeout(resolve, 20))) {
    if (await fn()) return
  }
  assert.fail('timed out')
}

const links = (html) => [...html.matchAll(/<a href="([^"]*)" class="([^"]*)">(.*?)<\/a>/g)].map((m) => [m[1], m[2], m[3]])

test('a page renders against the catalog: xrefs within and across books, a broken one, images', async (t) => {
  const { catalog } = await topic(t)
  const out = render(catalog, INDEX, [
    '= About `jam`',
    '',
    'See xref:inbox/channels.adoc[], xref:projects:agent-context.adoc[the context],',
    'xref:architecture::manual.adoc[] and xref:inbox/gone.adoc[].',
    '',
    'image::shot.png[A shot]',
  ].join('\n'))
  assert.equal(out.title, 'About <code>jam</code>')
  assert.equal(out.url, '/jam/goal/index.html')
  assert.deepEqual(links(out.html), [
    ['inbox/channels.html', 'xref page', 'Channels'],
    ['projects/agent-context.html', 'xref page', 'the context'],
    ['../../architecture/goal/manual.html', 'xref page', 'Manual'],
    ['#inbox/gone.adoc', 'xref unresolved', 'inbox/gone.adoc'],
  ])
  assert.match(out.html, /<img src="_images\/shot\.png" alt="A shot">/)
  // Each block carries its source line, for scrolling with the editor.
  assert.match(out.html, /class="paragraph specboard-line-3"/)
  assert.match(out.html, /class="imageblock specboard-line-6"/)
  assert.equal(catalog.byUrl('/jam/goal/_images/shot.png').contents.toString(), 'png\n')
})

test('the books\' extensions run: internal blocks are kept and marked, Mermaid waits as a draft', async (t) => {
  const { catalog } = await topic(t)
  const out = render(catalog, INDEX, '= About\n\n[.internal]\nTeam only.\n\n[mermaid,alt="A flow"]\n----\ngraph LR\n  a --> b\n----\n')
  assert.match(out.html, /class="paragraph internal specboard-line-4"/)
  assert.match(out.html, /class="listingblock specboard-diagram specboard-line-7"[\s\S]*graph LR/)
})

test('Mermaid renders with diagrams.js when asked for, and old renders leave the catalog', async (t) => {
  // diagrams.js wants a browser for mmdc; the fake mmdc never runs it.
  const browser = process.env.JAM_BROWSER
  process.env.JAM_BROWSER = '/fake/chrome'
  t.after(() => { if (browser === undefined) delete process.env.JAM_BROWSER; else process.env.JAM_BROWSER = browser })
  const { root } = await topic(t)
  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => '', mmdc: FAKE_MMDC })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const text = '= About\n\n[mermaid,alt="A flow"]\n----\ngraph LR\n----\n'
  const res = await fetch(`${base}/api/topics/x/render`, { method: 'POST', body: JSON.stringify({ file: INDEX, text, diagrams: true }) })
  const out = await res.json()
  assert.equal(out.diagrams, 'rendered')
  const src = /<img src="(_images\/_diagrams\/[0-9a-f]+\.svg)" alt="A flow">/.exec(out.html)?.[1]
  assert.ok(src, out.html)
  const svg = await fetch(new URL(src, `${base}/site/x${out.url}`))
  assert.equal(svg.headers.get('content-type'), 'image/svg+xml')
  assert.match(await svg.text(), /<title>A flow<\/title>/)

  const catalog = await app.preview.catalog('x')
  const diagramFiles = () => catalog.catalog.getFiles((f) => f.src.relative.startsWith('_diagrams/')).length
  for (const n of [1, 2, 3]) {
    const edit = text.replace('graph LR', `graph LR\n  a${n} --> b`)
    await fetch(`${base}/api/topics/x/render`, { method: 'POST', body: JSON.stringify({ file: INDEX, text: edit, diagrams: true }) })
  }
  assert.equal(diagramFiles(), 4)
  prune(catalog, out.html, 2)
  // The two newest stay, and so does the oldest, which the html shows.
  assert.equal(diagramFiles(), 3)
  assert.ok(catalog.byUrl(new URL(src, `http://x${out.url}`).pathname))
})

test('with no headless Chrome, a diagram shows its source with a note, and still needs alt', async (t) => {
  const { root } = await topic(t)
  // No JAM_BROWSER and no kit Chrome.
  const diagrams = { env: {}, kitBrowser: join(root, 'no-chrome') }
  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => '', mmdc: FAKE_MMDC, options: { preview: { diagrams } } })
  const server = await app.listen(0)
  t.after(() => server.close())
  const call = async (text) => (await fetch(`http://127.0.0.1:${server.address().port}/api/topics/x/render`, { method: 'POST', body: JSON.stringify({ file: INDEX, text, diagrams: true }) })).json()
  const out = await call('= About\n\n[mermaid,alt="A flow"]\n----\ngraph LR\n----\n')
  assert.equal(out.diagrams, 'rendered')
  assert.match(out.html, /Diagram not drawn: no headless Chrome[\s\S]*graph LR/)
  assert.doesNotMatch(out.html, /<img/)
  const noAlt = await call('= About\n\n[mermaid]\n----\ngraph LR\n----\n')
  assert.match(noAlt.diagrams, /line 4: a mermaid block needs alt=/)
})

test('the catalog follows pages added, removed and renamed on disk', async (t) => {
  const { wt, catalog } = await topic(t)
  catalog.watch()
  const resolves = () => !render(catalog, INDEX, '= About\n\nxref:fresh.adoc[]\n').html.includes('unresolved')
  assert.equal(resolves(), false)
  writeFileSync(join(wt, 'manual/modules/ROOT/pages/fresh.adoc'), '= Fresh\n')
  await until(resolves)
  assert.match(render(catalog, INDEX, '= About\n\nxref:fresh.adoc[]\n').html, />Fresh</)
  renameSync(join(wt, 'manual/modules/ROOT/pages/fresh.adoc'), join(wt, 'manual/modules/ROOT/pages/renamed.adoc'))
  await until(() => !resolves())
  assert.doesNotMatch(render(catalog, INDEX, '= About\n\nxref:renamed.adoc[]\n').html, /unresolved/)
  rmSync(join(wt, 'manual/modules/ROOT/images/shot.png'))
  await until(() => !catalog.byUrl('/jam/goal/_images/shot.png'))
  // A page's title is read from disk when an xref asks for it.
  writeFileSync(join(wt, 'manual/modules/ROOT/pages/renamed.adoc'), '= Retitled\n')
  assert.match(render(catalog, INDEX, '= About\n\nxref:renamed.adoc[]\n').html, />Retitled</)
})

test('the render route: a new page resolves at once, and a dropped image saves and resolves', async (t) => {
  const { root } = fixture(t)
  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => '' })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body) => {
    const res = await fetch(base + path, { method, body: body && (Buffer.isBuffer(body) ? body : JSON.stringify(body)) })
    return { status: res.status, body: await res.json() }
  }
  await call('POST', '/api/topics', { topic: 'x', title: 'X' })
  const text = '= About\n\nxref:brand-new.adoc[]\n'
  let out = (await call('POST', '/api/topics/x/render', { file: INDEX, text })).body
  assert.deepEqual([out.title, out.unresolved, out.diagrams], ['About', 1, 'draft'])
  await call('POST', '/api/topics/x/pages', { book: 'manual', module: 'ROOT', path: 'brand-new.adoc', title: 'Brand new' })
  out = (await call('POST', '/api/topics/x/render', { file: INDEX, text })).body
  assert.equal(out.unresolved, 0)
  assert.match(out.html, />Brand new</)
  assert.deepEqual((await call('GET', '/api/topics/x/page-at?url=%2Fjam%2Fgoal%2Fbrand-new.html')).body, { file: 'manual/modules/ROOT/pages/brand-new.adoc' })
  assert.deepEqual((await call('GET', '/api/topics/x/page-at?url=%2Fjam%2Fgoal%2Fnope.html')).body, { file: null })
  // The new page renders too.
  assert.equal((await call('POST', '/api/topics/x/render', { file: 'manual/modules/ROOT/pages/brand-new.adoc', text: '= Brand new\n' })).body.title, 'Brand new')

  const page = encodeURIComponent(INDEX)
  const up = await call('PUT', `/api/topics/x/image?page=${page}&name=My%20Shot.PNG`, Buffer.from('img'))
  assert.deepEqual(up.body, { file: 'manual/modules/ROOT/images/my-shot.png', name: 'my-shot.png' })
  assert.equal((await call('PUT', `/api/topics/x/image?page=${page}&name=my-shot.png`, Buffer.from('img2'))).body.name, 'my-shot-2.png')
  assert.equal(readFileSync(join(topics.worktree(root, 'x'), 'manual/modules/ROOT/images/my-shot-2.png'), 'utf8'), 'img2')
  out = (await call('POST', '/api/topics/x/render', { file: INDEX, text: '= About\n\nimage::my-shot.png[]\n' })).body
  assert.match(out.html, /<img src="_images\/my-shot\.png"/)
  assert.equal(await (await fetch(`${base}/site/x/jam/goal/_images/my-shot.png`)).text(), 'img')

  const both = await Promise.all([1, 2].map(() => call('PUT', `/api/topics/x/image?page=${page}&name=same.png`, Buffer.from('s'))))
  assert.deepEqual(both.map((r) => r.body.name).sort(), ['same-2.png', 'same.png'])
  assert.equal((await call('PUT', `/api/topics/x/image?page=${page}&name=notes.txt`, Buffer.from('x'))).status, 400)
  assert.equal((await call('PUT', `/api/topics/x/image?page=justfile&name=a.png`, Buffer.from('x'))).status, 400)
  assert.equal((await call('POST', '/api/topics/x/render', { file: 'justfile', text: '' })).status, 404)
  assert.equal((await call('POST', '/api/topics/nope/render', { file: INDEX, text: '' })).status, 404)
  assert.equal((await fetch(`${base}/site/x/jam/goal/index.html`)).status, 404)
})

test('an extension\'s logger prints errors and warnings, and drops info and debug as Antora\'s does at warn', (t) => {
  const printed = []
  for (const level of ['error', 'warn', 'info', 'debug', 'log']) t.mock.method(console, level, (...args) => printed.push([level, ...args]))
  const log = logger('diagrams')
  log.error('e')
  log.warn('w')
  log.info('i')
  log.debug('d')
  assert.deepEqual(printed, [['error', 'diagrams:', 'e'], ['warn', 'diagrams:', 'w']])
})

test('imageName keeps a dropped file\'s name safe', () => {
  assert.equal(imageName('Screen Shot 1.JPG'), 'screen-shot-1.jpg')
  assert.equal(imageName('../../x.png'), 'x.png')
  assert.throws(() => imageName('a.exe'), /not an image/)
})

test('unzip reads stored and deflated entries', () => {
  const entries = [['css/', Buffer.alloc(0), 0], ['css/site.css', Buffer.from('body{}'), 0], ['font/a.woff', Buffer.from('w'.repeat(100)), 8]]
  const locals = []
  const central = []
  let offset = 0
  for (const [name, data, method] of entries) {
    const body = method === 8 ? deflateRawSync(data) : data
    const n = Buffer.from(name)
    const local = Buffer.alloc(30)
    local.writeUInt32LE(0x04034b50, 0)
    local.writeUInt16LE(method, 8)
    local.writeUInt32LE(body.length, 18)
    local.writeUInt32LE(data.length, 22)
    local.writeUInt16LE(n.length, 26)
    const dir = Buffer.alloc(46)
    dir.writeUInt32LE(0x02014b50, 0)
    dir.writeUInt16LE(method, 10)
    dir.writeUInt32LE(body.length, 20)
    dir.writeUInt32LE(data.length, 24)
    dir.writeUInt16LE(n.length, 28)
    dir.writeUInt32LE(offset, 42)
    locals.push(local, n, body)
    central.push(dir, n)
    offset += 30 + n.length + body.length
  }
  const dir = Buffer.concat(central)
  const end = Buffer.alloc(22)
  end.writeUInt32LE(0x06054b50, 0)
  end.writeUInt16LE(entries.length, 10)
  end.writeUInt32LE(dir.length, 12)
  end.writeUInt32LE(offset, 16)
  const files = unzip(Buffer.concat([...locals, dir, end]))
  assert.deepEqual([...files.keys()], ['css/site.css', 'font/a.woff'])
  assert.equal(files.get('font/a.woff').toString(), 'w'.repeat(100))
})

test('a typical page renders in about 100 ms', async (t) => {
  const catalog = await new Catalog(REPO).load()
  const path = 'docs/modules/ROOT/pages/manual.adoc'
  const text = readFileSync(join(REPO, path), 'utf8')
  render(catalog, path, text)
  const times = []
  for (let i = 0; i < 5; i++) {
    const start = performance.now()
    render(catalog, path, text + `\nEdit ${i}.\n`)
    times.push(performance.now() - start)
  }
  times.sort((a, b) => a - b)
  assert.ok(times[2] < 100, `the median render took ${times[2]} ms`)
})

// --- Markdown books

// mixedServer serves a repository with an AsciiDoc manual and a Markdown
// architecture book (MIXED), with topic x open.
async function mixedServer (t, options = {}) {
  const { root } = fixture(t, { files: MIXED })
  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => '', options })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body) => {
    const res = await fetch(base + path, { method, body: body && (Buffer.isBuffer(body) ? body : JSON.stringify(body)) })
    return { status: res.status, body: await res.json().catch(() => null) }
  }
  await call('POST', '/api/topics', { topic: 'x', title: 'X' })
  return { root, app, base, call, wt: topics.worktree(root, 'x') }
}

const MD_INDEX = 'docs/INDEX.md'

test('a Markdown page renders through the book build: links in red and counted, source lines, its URL', async (t) => {
  const { base, call, wt } = await mixedServer(t)
  const text = readFileSync(join(wt, MD_INDEX), 'utf8')
  const out = (await call('POST', '/api/topics/x/render', { file: MD_INDEX, text })).body
  assert.equal(out.kind, 'markdown')
  assert.equal(out.title, 'Index')
  assert.equal(out.url, '/architecture/goal/INDEX.html')
  assert.equal(out.diagrams, 'draft')
  assert.match(out.html, /<h1 id="index">/)
  assert.match(out.html, /<a href="manual\.html">Manual<\/a>/)
  assert.match(out.html, /<a href="manual\.html#steps">/)
  // A link that names no page, or no section, shows red, and is counted.
  assert.match(out.html, /<a href="gone\.md" class="unresolved">/)
  assert.match(out.html, /<a href="manual\.html#nowhere" class="unresolved">/)
  assert.equal(out.unresolved, 2)
  assert.deepEqual(out.messages.map((m) => [m.level, m.line]), [['error', 6], ['error', 6]])
  // Each text keeps its source offset and line, for the editor's scroll.
  assert.match(out.html, /<span data-o="\d+" data-line="4">Index<\/span>/)
  assert.match(out.html, /<img src="images\/pic\.png" alt="A picture">/)
  // The page's links and images resolve under its URL.
  assert.deepEqual((await call('GET', '/api/topics/x/page-at?url=%2Farchitecture%2Fgoal%2Fusage%2Fserve.html')).body, { file: 'docs/usage/serve.md' })
  assert.deepEqual((await call('GET', '/api/topics/x/page-at?url=%2Farchitecture%2Fgoal%2Fnope.html')).body, { file: null })
  const img = await fetch(`${base}/site/x/architecture/goal/images/pic.png`)
  assert.equal(img.headers.get('content-type'), 'image/png')
  assert.equal(await img.text(), 'png\n')
  assert.equal(await (await fetch(`${base}/site/x/architecture/goal/attachments/proto.html`)).text(), '<p>proto</p>\n')
  assert.equal((await fetch(`${base}/site/x/architecture/goal/INDEX.html`)).status, 404)
  // A prototype beside a page opens in its own tab, served as is.
  assert.equal(await (await fetch(`${base}/files/x/docs/usage/attachments/serve.html`)).text(), '<p>serve</p>\n')
  // The tree route lists the Markdown book beside the AsciiDoc one.
  assert.deepEqual((await call('GET', '/api/topics/x/tree')).body.books.map((b) => [b.book, b.kind]), [['manual', 'asciidoc'], ['docs', 'markdown']])
  // The AsciiDoc book beside it renders as before.
  const adoc = (await call('POST', '/api/topics/x/render', { file: INDEX, text: '= About\n\nxref:inbox/gone.adoc[]\n' })).body
  assert.deepEqual([adoc.kind, adoc.title, adoc.unresolved, adoc.url], ['asciidoc', 'About', 1, '/jam/goal/index.html'])
})

test('when the book build does not load, Markdown books wait and the AsciiDoc books render', async (t) => {
  const { root, wt } = await mixedServer(t)
  const cfg = await topics.configOf(root, 'x')
  const logs = []
  // As bookbuild() does, the import fails the same way at every call: Node
  // keeps the module that failed, so only a restart loads it.
  const failed = Promise.reject(new Error("Cannot find package 'remark-rehype'"))
  failed.catch(() => {})
  const catalog = await new Catalog(wt, cfg, { log: (m) => logs.push(m), load: () => failed }).load()
  assert.ok(catalog.page(INDEX))
  assert.equal(catalog.markdownPage(MD_INDEX), null)
  assert.equal(catalog.markdownDir(MD_INDEX), 'docs')
  assert.match(catalog.unavailable, /remark-rehype/)
  await catalog.sync()
  // Logged once, not at each sync, saying a restart is needed.
  assert.equal(logs.length, 1)
  assert.match(logs[0], /book build did not load, so Markdown books don't render until the whiteboard restarts: .*remark-rehype/)
})

test('a Markdown book whose book.yml does not parse is logged once with its name, and its pages and tree say why', async (t) => {
  const { root, wt, call } = await mixedServer(t)
  writeFileSync(join(wt, 'docs/book.yml'), 'name: architecture\nnav: [nav.md\n')
  const logs = []
  const catalog = await new Catalog(wt, await topics.configOf(root, 'x'), { log: (m) => logs.push(m) }).load()
  assert.equal(catalog.markdownPage(MD_INDEX), null)
  await catalog.sync()
  await catalog.sync()
  assert.equal(logs.length, 1)
  assert.match(logs[0], /the Markdown book docs: docs\/book\.yml: /)
  assert.match(catalog.markdownError(MD_INDEX), /^docs\/book\.yml: /)
  // A different error is logged again; fixed, the book loads.
  writeFileSync(join(wt, 'docs/book.yml'), 'name: architecture\nnav: {\n')
  await catalog.sync()
  assert.equal(logs.length, 2)
  writeFileSync(join(wt, 'docs/book.yml'), MIXED['docs/book.yml'])
  await catalog.sync()
  assert.equal(catalog.markdownError(MD_INDEX), null)
  assert.ok(catalog.markdownPage(MD_INDEX))

  // A nav that is not a list is the book's error too, not the topic's.
  writeFileSync(join(wt, 'docs/book.yml'), 'name: architecture\ntitle: Architecture\nnav: nav.md\n')
  utimesSync(join(wt, 'docs/book.yml'), new Date(), new Date(Date.now() + 5000))
  await catalog.sync({ nav: true })
  assert.equal(catalog.markdownError(MD_INDEX), 'docs/book.yml: nav: a list of nav files')
  assert.ok(catalog.page(INDEX))
  for (const nav of ['nav.md', '[1]', '[{a: b}]', '[nav.md, 7]', '{a: nav.md}']) {
    writeFileSync(join(wt, 'docs/book.yml'), `name: architecture\ntitle: Architecture\nnav: ${nav}\n`)
    const bad = await new Catalog(wt, await topics.configOf(root, 'x'), { log: () => {} }).load()
    assert.equal(bad.markdownError(MD_INDEX), 'docs/book.yml: nav: a list of nav files', nav)
    const tree = await call('GET', '/api/topics/x/tree')
    assert.equal(tree.status, 200, nav)
    assert.equal(tree.body.books.find((b) => b.book === 'docs').error, 'docs/book.yml: nav: a list of nav files', nav)
  }

  writeFileSync(join(wt, 'docs/book.yml'), 'name: architecture\nnav: [nav.md\n')
  const render = await call('POST', '/api/topics/x/render', { file: MD_INDEX, text: '# Index\n' })
  assert.equal(render.status, 422)
  assert.match(render.body.error, /^docs\/book\.yml: /)
  const docs = (await call('GET', '/api/topics/x/tree')).body.books.find((b) => b.book === 'docs')
  assert.deepEqual(docs.items, [])
  assert.match(docs.error, /^docs\/book\.yml: /)
})

test('the tree route reads a Markdown book with the book build once, not at each request', async (t) => {
  let reads = 0
  const load = async () => {
    const m = await bookbuild()
    return { ...m, catalog: (...args) => { reads++; return m.catalog(...args) } }
  }
  const { app, call } = await mixedServer(t, { preview: { load } })
  // The route takes the books from the preview's Catalog, not one of its own.
  const catalog = await app.preview.catalog('x')
  const state = catalog.markdownState.bind(catalog)
  let used = 0
  catalog.markdownState = (book) => { used++; return state(book) }
  const tree = async () => (await call('GET', '/api/topics/x/tree')).body.books.find((b) => b.book === 'docs')
  for (let i = 0; i < 4; i++) assert.equal((await tree()).items[1].path, 'INDEX.md')
  // (The marks' comparisons read the tree from it too.)
  assert.ok(used >= 4, `used ${used}`)
  assert.equal(reads, 1)
})

test('a Markdown page\'s links follow New page, Remove, and sections added on disk', async (t) => {
  const { call, wt } = await mixedServer(t)
  const text = '---\n---\n# Index\n\n[](brand-new.md) and [](manual.md#more)\n'
  const render = async () => (await call('POST', '/api/topics/x/render', { file: MD_INDEX, text })).body
  assert.equal((await render()).unresolved, 2)
  const created = await call('POST', '/api/topics/x/pages', { book: 'docs', area: '', path: 'brand-new.md', title: 'Brand new' })
  assert.deepEqual(created.body, { file: 'docs/brand-new.md' })
  // Another page's section resolves as soon as it is on disk.
  writeFileSync(join(wt, 'docs/manual.md'), '---\n---\n# Manual\n\n## More\n')
  let out = await render()
  assert.equal(out.unresolved, 0)
  assert.match(out.html, /<a href="brand-new\.html">Brand new<\/a>/)
  // The new page renders too.
  assert.equal((await call('POST', '/api/topics/x/render', { file: 'docs/brand-new.md', text: '---\n---\n# Brand new\n' })).body.title, 'Brand new')
  assert.equal((await call('DELETE', `/api/topics/x/page?file=${encodeURIComponent('docs/brand-new.md')}`)).status, 200)
  out = await render()
  assert.equal(out.unresolved, 1)
  assert.equal((await call('POST', '/api/topics/x/render', { file: 'docs/brand-new.md', text: '' })).status, 404)
})

test('an image dropped on a Markdown page saves in the images/ folder beside it and resolves', async (t) => {
  const { base, call, wt } = await mixedServer(t)
  const put = (page, name, data) => call('PUT', `/api/topics/x/image?page=${encodeURIComponent(page)}&name=${name}`, Buffer.from(data))
  assert.deepEqual((await put(MD_INDEX, 'My%20Shot.PNG', 'img')).body, { file: 'docs/images/my-shot.png', name: 'my-shot.png' })
  assert.deepEqual((await put(MD_INDEX, 'pic.png', 'img2')).body, { file: 'docs/images/pic-2.png', name: 'pic-2.png' })
  assert.deepEqual((await put('docs/usage/serve.md', 'flow.svg', '<svg/>')).body, { file: 'docs/usage/images/flow.svg', name: 'flow.svg' })
  assert.equal(readFileSync(join(wt, 'docs/usage/images/flow.svg'), 'utf8'), '<svg/>')
  const out = (await call('POST', '/api/topics/x/render', { file: 'docs/usage/serve.md', text: '---\n---\n# Serve\n\n![A flow](images/flow.svg)\n' })).body
  assert.match(out.html, /<img src="images\/flow\.svg" alt="A flow">/)
  assert.doesNotMatch(out.html, /unresolved/)
  const svg = await fetch(new URL('images/flow.svg', `${base}/site/x${out.url}`))
  assert.equal(svg.headers.get('content-type'), 'image/svg+xml')
  assert.equal((await put('docs/nav.mdx', 'a.png', 'x')).status, 400)
  assert.equal((await put('docs/../README', 'a.png', 'x')).status, 400)
})

test('a Markdown page\'s mermaid fence is a draft until asked for, then renders after the worker warms it', async (t) => {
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
  const { call, wt } = await mixedServer(t, { preview: { worker } })
  const file = 'docs/manual-diagrams.md'
  const text = readFileSync(join(wt, file), 'utf8')
  const draft = (await call('POST', '/api/topics/x/render', { file, text })).body
  assert.equal(draft.diagrams, 'draft')
  assert.match(draft.html, /<code class="language-diagram">graph LR; A--&#x3E;B\n<\/code>|<code class="language-diagram">graph LR; A-->B\n<\/code>/)
  assert.equal(jobs.length, 0)
  const drawn = (await call('POST', '/api/topics/x/render', { file, text, diagrams: true })).body
  assert.equal(drawn.diagrams, 'rendered')
  assert.deepEqual(jobs.map(({ kind, dir, path, text }) => ({ kind, dir, path, text })), [{ kind: 'markdown', dir: join(wt, 'docs'), path: 'manual-diagrams.md', text }])
  assert.doesNotMatch(drawn.html, /language-diagram/)
  // A page with no fence asks the worker for nothing.
  await call('POST', '/api/topics/x/render', { file: MD_INDEX, text: '---\n---\n# Index\n', diagrams: true })
  assert.equal(jobs.length, 1)
})

test('the diagram worker renders a Markdown page with the book build', async (t) => {
  const { root } = fixture(t, { files: MIXED })
  await topics.open(root, { topic: 'x', title: 'X' }, { log: () => {} })
  const { Worker } = await import('node:worker_threads')
  const w = new Worker(new URL('../src/diagram-worker.js', import.meta.url), { workerData: {} })
  t.after(() => w.terminate())
  const ask = (job) => new Promise((resolve) => { w.once('message', resolve); w.postMessage(job) })
  const dir = join(topics.worktree(root, 'x'), 'docs')
  assert.deepEqual(await ask({ id: 1, kind: 'markdown', dir, path: 'manual-diagrams.md', text: '---\n---\n# D\n' }), { id: 1 })
  assert.match((await ask({ id: 2, kind: 'markdown', dir, path: 'nope.md', text: '' })).error, /not a page/)
})

test('the preview\'s styles include the book build\'s ui/ files, for Markdown pages', (t) => {
  const tmp = mkdtempSync(join(tmpdir(), 'specboard-ui-'))
  t.after(() => rmSync(tmp, { recursive: true, force: true }))
  const logs = []
  assert.equal(loadUI(tmp, (m) => logs.push(m), join(tmp, 'none')).has('markdown/book.css'), false)
  assert.ok(logs.some((m) => /a Markdown page's preview lacks the books' styles/.test(m)))
  mkdirSync(join(tmp, 'ui'))
  writeFileSync(join(tmp, 'ui', 'book.css'), 'main{}')
  assert.equal(loadUI(tmp, () => {}, join(tmp, 'ui')).get('markdown/book.css').toString(), 'main{}')
})
