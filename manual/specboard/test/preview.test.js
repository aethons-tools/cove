import assert from 'node:assert/strict'
import { readFileSync, renameSync, rmSync, writeFileSync } from 'node:fs'
import { dirname, join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { deflateRawSync } from 'node:zlib'
import { Catalog } from '../src/catalog.js'
import { imageName, prune } from '../src/preview.js'
import { render, STANDARDS } from '../src/render.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'
import { unzip } from '../src/ui.js'
import { fixture } from './fixture.js'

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
