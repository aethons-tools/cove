import assert from 'node:assert/strict'
import { chmodSync, existsSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { parse } from 'yaml'
import { around } from '../client/places.js'
import { createApp } from '../src/server.js'
import * as requests from '../src/requests.js'
import { FILES, fixture, hash } from './fixture.js'

const ARCH = 'metafore/books/architecture'
const MANUAL = `---
summary: The manual.
---
# Manual

## Steps

First :mf-change[one]{req=COV-1 id=1} step.

Second paragraph with words.

Third :mf-change[old words]{req=COV-2 id=1} here.

Last paragraph.

And the end.
`
// COV-1 changes a word of the manual; COV-2, another request, changes
// another line of it.
const files = {
  ...FILES,
  [`${ARCH}/manual.md`]: MANUAL,
  'metafore/requests/COV-2/request.yml': `title: Other
changelog: Another request
slots:
  1:
    anchored: ${hash('old words')}
    text: new words from two
`,
}

async function serve (t) {
  const { root } = fixture(t, { files })
  const app = await createApp({ root, log: () => {}, bundle: async () => 'bundle', checkpoints: { sweep: 3_600_000 } })
  const server = await app.listen(0)
  t.after(async () => {
    await app.cosync.close()
    server.close()
  })
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body, user = 'ana') => {
    const res = await fetch(base + path, { method, headers: { 'content-type': 'application/json', 'x-jam-user': user }, body: body && JSON.stringify(body) })
    return { status: res.status, body: await res.json().catch(() => null) }
  }
  const edited = []
  app.events.on('page-saved', (e) => edited.push(e))
  app.events.on('page-added', (e) => edited.push(e))
  app.events.on('page-removed', (e) => edited.push(e))
  await call('POST', '/api/requests/COV-1/open', {})
  const wt = requests.worktree(root, 'COV-1')
  const page = () => readFileSync(join(wt, ARCH, 'manual.md'), 'utf8')
  const yml = (id = 'COV-1') => parse(readFileSync(join(wt, 'metafore/requests', id, 'request.yml'), 'utf8'))
  const ymlText = (id = 'COV-1') => readFileSync(join(wt, 'metafore/requests', id, 'request.yml'), 'utf8')
  // at is the span of s in the page as it is now.
  const at = (s, text = page()) => {
    const start = text.indexOf(s)
    assert.ok(start >= 0, `${s} is not in ${text}`)
    return { start, end: start + s.length }
  }
  // textOf is the text a place's src names now: a page's, in the books or
  // added by COV-1, or a slot's.
  const textOf = (src, file) => {
    const slot = /^s:([^/]+)\/(.+)$/.exec(src)
    if (slot) return yml(slot[1]).slots?.[slot[2]]?.text ?? ''
    const books = join(wt, 'metafore/books', file)
    return readFileSync(existsSync(books) ? books : join(wt, 'metafore/requests/COV-1', file), 'utf8')
  }
  // place places a change as the screen does, with what its span holds now.
  const place = (body, user) => {
    const b = { file: 'architecture/manual.md', src: 'p', ...body }
    if (!b.expect && Number.isInteger(b.start)) b.expect = around(textOf(b.src, b.file), b.start, b.end ?? b.start)
    return call('POST', '/api/requests/COV-1/place', b, user)
  }
  const render = async () => (await call('POST', '/api/requests/COV-1/render', { file: 'architecture/manual.md' })).body
  return { root, app, wt, call, page, yml, ymlText, at, place, render, edited }
}

test('Enter on a selection places a change: an anchor in the page, a slot with its text and hash, rendered at once', { timeout: 60_000 }, async (t) => {
  const { call, page, yml, at, place, render, edited } = await serve(t)
  const out = await place({ kind: 'change', ...at('paragraph'), text: 'passage' })
  assert.equal(out.status, 200, JSON.stringify(out.body))
  assert.deepEqual(out.body, { slot: '2' })
  assert.match(page(), /^Second :mf-change\[paragraph\]\{req=COV-1 id=2\} with words\.$/m)
  assert.deepEqual(yml().slots[2], { anchored: hash('paragraph'), text: 'passage' })
  // The anchor and the slot are the editor's edits.
  assert.ok(edited.some((e) => e.by === 'ana' && e.files.includes(`${ARCH}/manual.md`)))
  assert.ok(edited.some((e) => e.by === 'ana' && e.files.includes('metafore/requests/COV-1/request.yml')))
  const html = (await render()).html
  assert.match(html, /<del class="overlay-was" data-req="COV-1" data-place="s:COV-1\/2:0-7">.*paragraph.*<\/del><ins [^>]*data-place="s:COV-1\/2:0-7"><span data-place="s:COV-1\/2:0-7">passage<\/span><\/ins>/)

  // A selection across blocks is a container around them.
  const wide = await place({ kind: 'change', start: at('paragraph.').start, end: at('And the').end, text: 'Last words.' })
  assert.equal(wide.status, 200, JSON.stringify(wide.body))
  assert.match(page(), /\n\n:::mf-change\{req=COV-1 id=3\}\n\nLast paragraph\.\n\nAnd the end\.\n\n:::\n$/)

  const changes = (await call('GET', '/api/requests/COV-1/changes')).body
  assert.deepEqual(changes.pages, [{ page: 'architecture/manual.md', kind: 'changed' }])
  assert.deepEqual(changes.removed, [])
  assert.deepEqual(changes.slots.map((s) => [s.slot, s.page, s.kind, s.form, s.stale]), [
    ['1', 'architecture/manual.md', 'change', 'inline', false],
    ['2', 'architecture/manual.md', 'change', 'inline', false],
    ['3', 'architecture/manual.md', 'change', 'container', false],
  ])
  assert.equal(changes.slots[1].line, 10)
})

test('+ places an insert, in a line or between blocks, and Delete deletes at once; Drop takes each back', { timeout: 60_000 }, async (t) => {
  const { call, page, yml, at, place, render } = await serve(t)
  const before = page()
  const inline = await place({ kind: 'insert', start: at('with words').start, text: 'new ' })
  assert.equal(inline.status, 200, JSON.stringify(inline.body))
  assert.match(page(), /^Second paragraph :mf-insert\{req=COV-1 id=2\}with words\.$/m)
  assert.deepEqual(yml().slots[2], { text: 'new ' })

  const leaf = await place({ kind: 'insert', start: at('Last paragraph.').start, block: true, text: 'A new paragraph.' })
  assert.equal(leaf.status, 200, JSON.stringify(leaf.body))
  assert.match(page(), /here\.\n\n::mf-insert\{req=COV-1 id=3\}\n\nLast paragraph\.$/m)
  // At a block's end, after it.
  const end = await place({ kind: 'insert', start: at('the end.').end, block: true, text: 'The very end.' })
  assert.equal(end.status, 200, JSON.stringify(end.body))
  assert.match(page(), /And the end\.\n\n::mf-insert\{req=COV-1 id=4\}\n$/)
  assert.equal((await call('POST', '/api/requests/COV-1/drop', { slot: '4' })).status, 200)

  // Text within a block: an inline change with empty text.
  const cut = await place({ kind: 'delete', ...at('paragraph :mf-insert') })
  assert.equal(cut.status, 422, 'a delete around an anchor is refused')
  const del = await place({ kind: 'delete', ...at('Second') })
  assert.equal(del.status, 200, JSON.stringify(del.body))
  assert.match(page(), /^:mf-change\[Second\]\{req=COV-1 id=4\} paragraph/m)
  assert.deepEqual(yml().slots[4], { anchored: hash('Second'), text: '' })
  // Whole blocks: a delete container.
  const block = await place({ kind: 'delete', start: at('Last paragraph.').start, end: at('Last paragraph.').end })
  assert.equal(block.status, 200, JSON.stringify(block.body))
  assert.match(page(), /:::mf-delete\{req=COV-1 id=5\}\n\nLast paragraph\.\n\n:::/)
  assert.deepEqual(yml().slots[5], { anchored: hash('Last paragraph.') })
  const html = (await render()).html
  assert.match(html, /<ins [^>]*data-place="s:COV-1\/3:0-16">.*A new paragraph\./s)
  assert.match(html, /<del class="overlay-was" data-req="COV-1" data-place="s:COV-1\/4:0-0">/)
  assert.match(html, /<div class="overlay-old" data-req="COV-1" data-place="s:COV-1\/5:0-0">/)
  const kinds = (await call('GET', '/api/requests/COV-1/changes')).body.slots.map((s) => [s.slot, s.kind, s.form])
  assert.deepEqual(kinds, [['1', 'change', 'inline'], ['2', 'insert', 'inline'], ['3', 'insert', 'leaf'], ['4', 'change', 'inline'], ['5', 'delete', 'container']])

  for (const slot of ['5', '4', '3', '2']) {
    const out = await call('POST', '/api/requests/COV-1/drop', { slot })
    assert.equal(out.status, 200, JSON.stringify(out.body))
  }
  assert.equal(page(), before)
  assert.deepEqual(Object.keys(yml().slots), ['1'])
  assert.equal((await call('POST', '/api/requests/COV-1/drop', { slot: '9' })).status, 404)
})

test('the server refuses a change where the format allows no anchor, and says why', { timeout: 60_000 }, async (t) => {
  const { page, at, place } = await serve(t)
  const before = page()
  const front = await place({ kind: 'change', ...at('The manual.'), text: 'x' })
  assert.deepEqual([front.status, front.body.error], [422, "it's in the front matter"])
  // Inside another request's change, not in this one's after.
  const other = await place({ kind: 'change', ...at('old'), text: 'x' })
  assert.equal(other.status, 422)
  assert.match(other.body.error, /inside COV-2's anchor for slot 1: write it in that slot's text, after COV-2/)
  const across = await place({ kind: 'change', start: at('Third').start, end: at('old').end, text: 'x' })
  assert.match(across.body.error, /across part of COV-2's anchor/)
  // Inside this request's own change: its panel changes it.
  const own = await place({ kind: 'change', src: 's:COV-1/1', start: 0, end: 3, text: 'x' })
  assert.match(own.body.error, /in COV-1's own change, slot 1/)
  assert.equal((await place({ kind: 'move', start: 0, end: 1 })).status, 400)
  assert.equal(page(), before)
})

test('a stale slot shows so, and Re-anchor writes the hash of what its anchor encloses now: a change, a delete, a block change', { timeout: 60_000 }, async (t) => {
  const { call, wt, page, yml, at, place } = await serve(t)
  assert.equal((await place({ kind: 'delete', start: at('Last').start, end: at('Last paragraph.').end })).status, 200)
  assert.equal((await place({ kind: 'change', start: at('Second').start, end: at('Second paragraph with words.').end + 2, text: 'Two.' })).status, 200)
  assert.match(page(), /:::mf-delete\{req=COV-1 id=2\}/)
  assert.match(page(), /:::mf-change\{req=COV-1 id=3\}/)
  // A merge from main changed the text each anchor encloses.
  writeFileSync(join(wt, ARCH, 'manual.md'), page().replace('[one]', '[one more]').replace('Last paragraph', 'Last para').replace('with words', 'with more words'))
  const slot = async (n) => (await call('GET', `/api/requests/COV-1/slots/COV-1/${n}`)).body
  assert.deepEqual(await slot(1), { req: 'COV-1', slot: '1', kind: 'change', form: 'inline', page: 'architecture/manual.md', line: 8, stale: true, text: 'two', original: 'one more', title: 'One step' })
  assert.deepEqual([(await slot(2)).stale, (await slot(2)).original.trim()], [true, 'Last para.'])
  assert.deepEqual([(await slot(3)).stale, (await slot(3)).original.trim()], [true, 'Second paragraph with more words.'])
  assert.deepEqual((await call('GET', '/api/requests/COV-1/changes')).body.slots.map((s) => s.stale), [true, true, true])
  for (const n of ['1', '2', '3']) {
    const out = await call('POST', '/api/requests/COV-1/reanchor', { slot: n })
    assert.equal(out.status, 200, JSON.stringify(out.body))
  }
  assert.equal(yml().slots[1].anchored, hash('one more'))
  assert.equal(yml().slots[2].anchored, hash('Last para.'))
  assert.equal(yml().slots[3].anchored, hash('Second paragraph with more words.'))
  assert.deepEqual((await call('GET', '/api/requests/COV-1/changes')).body.slots.map((s) => s.stale), [false, false, false])
  // Drop takes the block anchors back too.
  for (const n of ['3', '2']) assert.equal((await call('POST', '/api/requests/COV-1/drop', { slot: n })).status, 200)
  assert.doesNotMatch(page(), /:::/)
  // An insert has no hash.
  assert.equal((await place({ kind: 'insert', start: at('step.').start, text: 'x ' })).status, 200)
  assert.equal((await call('POST', '/api/requests/COV-1/reanchor', { slot: '2' })).status, 422)
})

test('Enter in another request\'s panel writes this request after it: its anchor goes in that slot\'s text', { timeout: 60_000 }, async (t) => {
  const { call, yml, ymlText, place, render } = await serve(t)
  const other = (await call('GET', '/api/requests/COV-1/slots/COV-2/1')).body
  assert.deepEqual([other.kind, other.form, other.page, other.line, other.original, other.text], ['change', 'inline', 'architecture/manual.md', 12, 'old words', 'new words from two'])
  // Before, COV-2's change renders as-is, as an anchor of a request not applied.
  const before = await render()
  assert.deepEqual(before.anchors.map((a) => [a.req, a.slot, a.kind]), [['COV-2', '1', 'change']])
  assert.doesNotMatch(before.html, /new words from two/)

  const text = 'new words from two'
  const out = await place({ kind: 'change', src: 's:COV-2/1', start: text.indexOf('two'), end: text.length, text: 'three' })
  assert.equal(out.status, 200, JSON.stringify(out.body))
  assert.equal(yml('COV-2').slots[1].text, 'new words from :mf-change[two]{req=COV-1 id=2}')
  assert.deepEqual(yml().after, ['COV-2'])
  assert.deepEqual(yml().slots[2], { anchored: hash('two'), text: 'three' })
  // Now COV-2's changes render applied, with COV-1's change in its text.
  const after = await render()
  assert.deepEqual(after.anchors, [])
  assert.match(after.html, /data-req="COV-2"/)
  assert.match(after.html, /<ins [^>]*data-place="s:COV-1\/2:0-5"><span data-place="s:COV-1\/2:0-5">three<\/span><\/ins>/)
  const slots = (await call('GET', '/api/requests/COV-1/changes')).body.slots
  assert.deepEqual(slots.find((s) => s.slot === '2'), { slot: '2', kind: 'change', form: 'inline', page: 'architecture/manual.md', line: 12, in: { req: 'COV-2', slot: '1' }, stale: false })

  // An insert there needs no selection.
  const ins = await place({ kind: 'insert', src: 's:COV-2/1', start: 0, text: 'Quite ' })
  assert.equal(ins.status, 200, JSON.stringify(ins.body))
  // Dropping the last of its anchors there takes COV-2 off after.
  await call('POST', '/api/requests/COV-1/drop', { slot: '2' })
  assert.deepEqual(yml().after, ['COV-2'])
  await call('POST', '/api/requests/COV-1/drop', { slot: ins.body.slot })
  assert.equal(yml().after, undefined)
  assert.equal(yml('COV-2').slots[1].text, 'new words from two')
  assert.doesNotMatch(ymlText(), /after/)
})

test('the server never writes an after that leads back to the request', { timeout: 60_000 }, async (t) => {
  const { wt, call, yml, place } = await serve(t)
  writeFileSync(join(wt, 'metafore/requests/COV-2/request.yml'), `title: Other
changelog: Another request
after:
  - COV-1
slots:
  1:
    anchored: ${hash('old words')}
    text: new words from two
`)
  const out = await place({ kind: 'insert', src: 's:COV-2/1', start: 0, text: 'x' })
  assert.equal(out.status, 422)
  assert.match(out.body.error, /COV-2 is after COV-1 already/)
  assert.equal(yml().after, undefined)
  assert.equal((await call('GET', '/api/requests/COV-1/slots/COV-2/1')).body.text, 'new words from two')
})

test('New page creates the page in the request\'s directory with its nav entry; Remove and Restore change the request\'s pages', { timeout: 60_000 }, async (t) => {
  const { wt, call, yml, edited, place } = await serve(t)
  const made = await call('POST', '/api/requests/COV-1/pages', { book: 'architecture', area: '', path: 'manual-boards.md', title: 'Boards' })
  assert.equal(made.status, 200, JSON.stringify(made.body))
  assert.deepEqual(made.body, { file: 'architecture/manual-boards.md' })
  const file = join(wt, 'metafore/requests/COV-1/architecture/manual-boards.md')
  assert.match(readFileSync(file, 'utf8'), /^---\nsummary: \nread_when: \nowns: \nprereqs: \ntier: leaf\nupdated: \d{4}-\d\d-\d\d\n---\n# Boards\n$/)
  // After the last entry in the same directory, at its depth.
  assert.equal(readFileSync(join(wt, ARCH, 'nav.md'), 'utf8'), '- [](INDEX.md)\n  - [The manual](manual.md)\n    - [](manual-diagrams.md)\n    - ::mf-insert{req=COV-1 id=2}\n- Decisions\n  - [](decisions/0001.md)\n')
  assert.deepEqual(yml().slots[2], { text: '[](manual-boards.md)' })
  assert.ok(edited.some((e) => e.by === 'ana' && e.files.includes('metafore/requests/COV-1/architecture/manual-boards.md')))
  const tree = (await call('GET', '/api/requests/COV-1/tree')).body
  assert.ok(tree.books[0].items.some((it) => it.file === 'architecture/manual-boards.md' && it.flag === 'new' && it.depth === 3))
  assert.equal((await call('POST', '/api/requests/COV-1/pages', { book: 'architecture', area: '', path: 'manual.md', title: 'Again' })).status, 409)
  assert.equal((await call('POST', '/api/requests/COV-1/pages', { book: 'architecture', area: 'nope', path: 'x.md', title: 'X' })).status, 400)

  // On a page the request adds, + edits the file where it lands.
  const text = readFileSync(file, 'utf8')
  const ins = await place({ file: 'architecture/manual-boards.md', kind: 'insert', start: text.length, block: true, text: 'A board.' })
  assert.deepEqual([ins.status, ins.body], [200, { slot: null }])
  assert.equal(readFileSync(file, 'utf8'), text + '\nA board.\n')
  const chg = await place({ file: 'architecture/manual-boards.md', kind: 'change', start: text.length + 3, end: text.length + 8, text: 'whiteboard' })
  assert.equal(chg.status, 200, JSON.stringify(chg.body))
  assert.equal(readFileSync(file, 'utf8'), text + '\nA whiteboard.\n')
  const page = await (await call('POST', '/api/requests/COV-1/render', { file: 'architecture/manual-boards.md' })).body
  assert.equal(page.added, 'COV-1')
  assert.match(page.html, /A whiteboard\./)

  // Remove, on a page the request adds, deletes it and its nav entry's slot.
  const gone = await call('POST', '/api/requests/COV-1/remove', { file: 'architecture/manual-boards.md' })
  assert.equal(gone.status, 200, JSON.stringify(gone.body))
  assert.equal(existsSync(file), false)
  assert.doesNotMatch(readFileSync(join(wt, ARCH, 'nav.md'), 'utf8'), /mf-insert/)
  assert.deepEqual(Object.keys(yml().slots), ['1'])

  // On a page in the books, it lists the page under removes, with its hash;
  // Restore takes it off.
  const removed = await call('POST', '/api/requests/COV-1/remove', { file: 'architecture/decisions/0001.md' })
  assert.equal(removed.status, 200, JSON.stringify(removed.body))
  assert.deepEqual(yml().removes, { 'architecture/decisions/0001.md': hash('---\n---\n# ADR 1\n') })
  assert.deepEqual((await call('GET', '/api/requests/COV-1/changes')).body.removed, ['architecture/decisions/0001.md'])
  assert.equal((await call('POST', '/api/requests/COV-1/restore', { file: 'architecture/decisions/0001.md' })).status, 200)
  assert.equal(yml().removes, undefined)
  assert.equal((await call('POST', '/api/requests/COV-1/restore', { file: 'architecture/decisions/0001.md' })).status, 404)
})

test('a change made on an older render is refused where the text has changed since, and never lands on other text', { timeout: 60_000 }, async (t) => {
  const { page, at, place } = await serve(t)
  // B selects "Last" and opens the dialog; meanwhile A inserts before it.
  const seen = at('Last')
  const expect = around(page(), seen.start, seen.end)
  assert.equal((await place({ kind: 'insert', start: at('with words').start, text: 'new ' })).status, 200)
  const before = page()
  const late = await place({ kind: 'change', ...seen, expect, text: 'Final' })
  assert.equal(late.status, 409, JSON.stringify(late.body))
  assert.match(late.body.error, /changed since the page rendered/)
  assert.equal(page(), before)
  // So is a body that doesn't say what it saw.
  assert.equal((await place({ kind: 'change', ...at('Last'), expect: 'what I saw', text: 'x' })).status, 400)
  // On the page as it is now, it lands.
  assert.equal((await place({ kind: 'change', ...at('Last'), text: 'Final' })).status, 200)
  assert.match(page(), /:mf-change\[Last\]\{req=COV-1 id=3\} paragraph\./)
})

test('a span not in the text is a 422 that names it; a stale one, or one whose expect leaves out what is round it, a 409', { timeout: 60_000 }, async (t) => {
  const { page, at, place } = await serve(t)
  const len = page().length
  for (const [start, end] of [[-1, 3], [len, len + 5], [5, 2]]) {
    const out = await place({ kind: 'change', start, end, expect: { before: '', text: '', after: '' }, text: 'x' })
    assert.deepEqual([out.status, out.body.error], [422, `the span ${start}-${end} isn't in the text, 0-${len}`])
  }
  // An insert with empty before and after can't skip the check.
  const { start } = at('with words')
  const bare = await place({ kind: 'insert', start, expect: { before: '', text: '', after: '' }, text: 'new ' })
  assert.equal(bare.status, 409, JSON.stringify(bare.body))
  // At the text's ends, before or after is as short as the text there.
  assert.equal((await place({ kind: 'insert', start: len, block: true, text: 'The end.' })).status, 200)
  assert.equal(page().length > len, true)
})

test('when request.yml fails to write, the page, the nav and a new page go back', { timeout: 60_000 }, async (t) => {
  const { wt, call, page, ymlText, at, place } = await serve(t)
  const dir = join(wt, 'metafore/requests/COV-1')
  const nav = () => readFileSync(join(wt, ARCH, 'nav.md'), 'utf8')
  // A slot to drop, placed while request.yml can be written.
  assert.equal((await place({ kind: 'change', ...at('paragraph'), text: 'passage' })).status, 200)
  const was = [page(), nav(), ymlText()]
  chmodSync(dir, 0o555)
  // The fixture's folder may be gone by then: its hook runs first.
  t.after(() => { try { chmodSync(dir, 0o755) } catch {} })
  assert.equal((await place({ kind: 'change', ...at('Last'), text: 'Final' })).status, 500)
  assert.equal((await call('POST', '/api/requests/COV-1/drop', { slot: '2' })).status, 500)
  assert.equal((await call('POST', '/api/requests/COV-1/pages', { book: 'architecture', area: '', path: 'more.md', title: 'More' })).status, 500)
  assert.deepEqual([page(), nav(), ymlText()], was)
  assert.equal(existsSync(join(dir, 'architecture/more.md')), false)
  // Once it can be written, they land.
  chmodSync(dir, 0o755)
  assert.equal((await call('POST', '/api/requests/COV-1/drop', { slot: '2' })).status, 200)
  assert.doesNotMatch(page(), /id=2/)
})

test('a change, Remove, and Restore take only a page of the books: nothing outside them, and no nav or book.yml', { timeout: 60_000 }, async (t) => {
  const { root, wt, call, yml, place } = await serve(t)
  const victim = join(wt, '..', 'victim.md')
  writeFileSync(victim, 'Victim text here.\n')
  for (const file of ['../../../victim.md', '../requests/COV-2/request.yml', 'architecture/nav.md', 'architecture/book.yml', 'architecture/./manual.md', 'manual.md', '/etc/passwd.md']) {
    const out = await place({ kind: 'change', file, start: 6, end: 12, expect: { before: 'Victim', text: ' text ', after: '' }, text: 'x' })
    assert.equal(out.status, 400, `${file}: ${JSON.stringify(out.body)}`)
    assert.equal((await call('POST', '/api/requests/COV-1/remove', { file })).status, 400, file)
  }
  assert.equal(readFileSync(victim, 'utf8'), 'Victim text here.\n')
  assert.equal(readFileSync(join(wt, ARCH, 'nav.md'), 'utf8').includes('mf-'), false)
  assert.deepEqual(Object.keys(yml().slots), ['1'])
  assert.equal(yml().removes, undefined)
  assert.ok(root)
})
