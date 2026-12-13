import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, test } from 'node:test'
import { overlay } from '../requests/overlay.js'
import { hash, pageHash, strip } from '../requests/model.js'
import { catalog, render } from '../index.js'
import { site } from '../site.js'
import { book, page } from './helpers.js'

const ROOT = fileURLToPath(new URL('fixture-requests-overlay', import.meta.url))
const BOOK = path.join(ROOT, 'metafore/books/architecture')
const CLI = fileURLToPath(new URL('../cli.js', import.meta.url))

const outs = []
process.on('exit', () => {
  for (const dir of outs) fs.rmSync(dir, { recursive: true, force: true })
})
const tmp = () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bookbuild-overlay-'))
  outs.push(dir)
  return dir
}

// The fixture: COV-1000 changes, inserts and deletes in plan.md, removes
// old.md, and deletes its nav entry; COV-1002 is after COV-1000, its anchor in
// COV-1000's slot text; COV-1001 is in conflict with COV-1000, and COV-1004 is
// after COV-1001; COV-1003 changes guide.md, inserts in a list item, and adds
// new-page.md and its nav entry; fixes changes a phrase.
const plan = (o) => o.pages.get('architecture/plan.md')

describe('overlay(): the pages with the chosen requests applied', () => {
  test('All requests applies the requests in after order, and leaves out one in conflict and one after it', () => {
    const o = overlay(ROOT, 'all')
    assert.deepEqual(o.applied, ['COV-1000', 'COV-1002', 'COV-1003', 'fixes'])
    assert.deepEqual(o.left, [
      { req: 'COV-1001', reason: 'conflict', with: ['COV-1000'] },
      { req: 'COV-1004', reason: 'after', with: ['COV-1001'] }
    ])
    assert.equal(plan(o).replace(/\s+/g, ' '), '--- summary: The fixture\'s plan, with the design\'s example. --- # Plan ' +
      '* A live run on an API-key principal, to measure cost per session and check prompt caching from two different strategies. ' +
      '* Check the API status history for the past 90 days. ' +
      'The runs report to the weekly reviews, and the plan ends there. ')
    assert.doesNotMatch([...o.pages.values()].join('\n'), /overlay|mf-(change|insert|delete)\{req=(?!COV-9)/)
  })

  test('each request applied has the pages it changes, adds and removes', () => {
    const o = overlay(ROOT, 'all')
    const changes = Object.fromEntries([...o.changes].map(([id, c]) => [id, { ...c, removed: c.removed.map((r) => r.page) }]))
    assert.deepEqual(changes, {
      'COV-1000': { changed: ['architecture/nav.md', 'architecture/plan.md'], added: [], removed: ['architecture/old.md'] },
      'COV-1002': { changed: ['architecture/plan.md'], added: [], removed: [] },
      'COV-1003': { changed: ['architecture/guide.md', 'architecture/nav.md'], added: ['architecture/new-page.md'], removed: [] },
      fixes: { changed: ['architecture/plan.md'], added: [], removed: [] }
    })
    assert.match(o.changes.get('COV-1000').removed[0].text, /^# Old$/m)
  })

  test('choosing a request chooses the requests in its after, applied first', () => {
    const o = overlay(ROOT, ['COV-1002'])
    assert.deepEqual(o.applied, ['COV-1000', 'COV-1002'])
    assert.deepEqual(o.left, [])
    assert.match(plan(o), /check prompt caching from two different strategies\./)
    // fixes isn't chosen: its anchor stays.
    assert.match(plan(o), /:mf-change\[weekly {3}review\]\{req=fixes id=1\}/)
  })

  test('a request in conflict is left out, and so is one after it, with its anchors kept', () => {
    const o = overlay(ROOT, ['COV-1004'])
    assert.deepEqual(o.applied, [])
    assert.deepEqual(o.left, [
      { req: 'COV-1001', reason: 'conflict', with: ['COV-1000'] },
      { req: 'COV-1004', reason: 'after', with: ['COV-1001'] }
    ])
    assert.equal(plan(o), fs.readFileSync(path.join(BOOK, 'plan.md'), 'utf8'))
  })

  test('an id that is no request is left out', () => {
    const o = overlay(ROOT, ['COV-404', 'fixes'])
    assert.deepEqual(o.applied, ['fixes'])
    assert.deepEqual(o.left, [{ req: 'COV-404', reason: 'unknown' }])
  })

  test('new pages and removed pages apply too', () => {
    const all = overlay(ROOT, 'all')
    assert.equal(all.pages.has('architecture/old.md'), false)
    assert.equal(all.pages.get('architecture/new-page.md'), fs.readFileSync(path.join(ROOT, 'metafore/requests/COV-1003/architecture/new-page.md'), 'utf8'))
    assert.equal(all.pages.get('architecture/nav.md').replace(/\s+/g, ' '), '* [](guide.md) * [](plan.md) * [](new-page.md) ')
    const some = overlay(ROOT, ['COV-1003'])
    assert.equal(some.pages.has('architecture/old.md'), true)
    assert.equal(some.pages.has('architecture/new-page.md'), true)
    assert.deepEqual(overlay(ROOT, ['fixes']).pages.has('architecture/new-page.md'), false)
  })

  test('the marked text marks each request\'s text and its removed blocks, in a list item too', () => {
    const o = overlay(ROOT, 'all')
    assert.equal(o.marked.get('architecture/plan.md').split('# Plan\n\n')[1], `::overlay{req=COV-1000 kind=new}
* A live run on an API-key principal,
to measure cost per session and check prompt caching :overlay[from two]{req=COV-1002} different strategies.

::overlay-end
::overlay{req=COV-1000 kind=new}
* Check the API status history for the past 90 days.

::overlay-end
::overlay{req=COV-1000 kind=old}
* A per-role check of the tooling gap.
::overlay-end

The runs report to the :overlay[weekly reviews]{req=fixes},
and the
plan ends there.
`)
    assert.match(o.marked.get('architecture/guide.md'), /\* Step one\.\n\n {2}::overlay\{req=COV-1003 kind=new\}\n {2}See the new page\.\n\n {2}::overlay-end\n/)
  })

  // repo writes a repository of files to a temp dir, and returns its root.
  const repo = (files) => {
    const root = tmp()
    for (const [p, text] of Object.entries(files)) {
      fs.mkdirSync(path.dirname(path.join(root, p)), { recursive: true })
      fs.writeFileSync(path.join(root, p), text)
    }
    return root
  }
  const request = (id, slots, more = '') => [`metafore/requests/${id}/request.yml`,
    `title: ${id}\nchangelog: ${id}\n${more}slots:\n` + Object.entries(slots).map(([n, text]) => `  ${n}:\n    text: ${JSON.stringify(text)}\n`).join('')]

  test('requests whose after goes round are left out, and one after them', () => {
    const root = repo(Object.fromEntries([
      ['metafore/books/b/a.md', page('Text :mf-insert{req=A id=1} and :mf-insert{req=B id=1} and :mf-insert{req=C id=1}.')],
      request('A', { 1: 'a' }, 'after: [B]\n'),
      request('B', { 1: 'b' }, 'after: [A]\n'),
      request('C', { 1: 'c' }, 'after: [A]\n')
    ]))
    const o = overlay(root, 'all')
    assert.deepEqual(o.applied, [])
    assert.deepEqual(o.left, [{ req: 'A', reason: 'cycle' }, { req: 'B', reason: 'cycle' }, { req: 'C', reason: 'after', with: ['A'] }])
  })

  test('a request left out is reported once, however often it is named', () => {
    const root = repo(Object.fromEntries([
      ['metafore/books/b/a.md', page('Text :mf-insert{req=X id=1} and :mf-insert{req=Y id=1}.')],
      ['metafore/requests/D/request.yml', 'title: [\n'],
      request('X', { 1: 'x' }, 'after: [D]\n'),
      request('Y', { 1: 'y' }, 'after: [D]\n')
    ]))
    assert.deepEqual(overlay(root, 'all').left.map((l) => l.req), ['D', 'X', 'Y'])
    assert.deepEqual(overlay(root, ['Q', 'Q']).left, [{ req: 'Q', reason: 'unknown' }])
  })

  test('a request with an anchor in the slot text of one not in its after is left out', () => {
    const root = repo(Object.fromEntries([
      ['metafore/books/b/a.md', page('Text :mf-insert{req=Z id=1}.')],
      request('Z', { 1: 'z :mf-insert{req=W id=1}' }),
      request('W', { 1: 'w' })
    ]))
    const o = overlay(root, ['W'])
    assert.deepEqual(o.applied, [])
    assert.deepEqual(o.left, [{ req: 'W', reason: 'not-after', with: ['Z'] }])
  })

  test('a new block of raw HTML keeps its end marker out', () => {
    const root = repo(Object.fromEntries([
      ['metafore/books/b/a.md', page('::mf-insert{req=R id=1}\n\nAfter para.')],
      request('R', { 1: '<table>\n<tr><td colspan="2">wide</td></tr>\n</table>\n' })
    ]))
    const text = overlay(root, ['R']).pages.get('b/a.md')
    assert.doesNotMatch(text, /overlay/)
    assert.match(text, /<\/table>\n\nAfter para\./)
  })

  test('the text a request puts in a line keeps its brackets and backslashes', () => {
    for (const [slot, want] of [
      ['a ] b', ':overlay[a &#093; b]{req=R}'],
      ['see [note', ':overlay[see &#091;note]{req=R}'],
      ['x\\', ':overlay[x&#092;]{req=R}'],
      ['see [the doc](a.md)', ':overlay[see [the doc](a.md)]{req=R}'],
      ['\\[1\\]', ':overlay[\\[1\\]]{req=R}'],
      ['use `[a]` here', ':overlay[use `[a]` here]{req=R}'],
      ['use `a]` here', ':overlay[use ]{req=R}`a]`:overlay[ here]{req=R}'],
      ['`a]`', ':overlay[]{req=R}`a]`'],
      ['write &#91;x](y) here', ':overlay[write &#91;x&#093;(y) here]{req=R}'],
      ['a &#38; b &#93; `&#91;`', ':overlay[a &#38; b &#93; `&#91;`]{req=R}'],
      ['see [x](http://a/&#91;) <span title="&#91;">y</span>', ':overlay[see [x](http://a/&#91;) <span title="&#91;">y</span>]{req=R}']
    ]) {
      const root = repo(Object.fromEntries([
        ['metafore/books/b/a.md', page('Text :mf-insert{req=R id=1} end.')],
        request('R', { 1: slot })
      ]))
      const o = overlay(root, ['R'])
      assert.ok(o.marked.get('b/a.md').includes(`Text ${want} end.`), slot)
      assert.ok(o.pages.get('b/a.md').includes(`Text ${slot} end.`), slot)
    }
  })

  test('the text in a later request\'s line keeps its brackets inside an earlier one\'s', () => {
    const root = repo(Object.fromEntries([
      ['metafore/books/b/a.md', page('Text :mf-insert{req=A id=1} end.')],
      request('A', { 1: 'see [a :mf-insert{req=B id=1} x' }),
      request('B', { 1: 'b ] c' }, 'after: [A]\n')
    ]))
    const o = overlay(root, ['B'])
    assert.ok(o.marked.get('b/a.md').includes('Text :overlay[see &#091;a :overlay[b &#093; c]{req=B} x]{req=A} end.'))
    assert.ok(o.pages.get('b/a.md').includes('Text see [a b ] c x end.'))
  })

  test('a request not after the one whose slot text holds its anchor is left out, though both are chosen', () => {
    const root = repo(Object.fromEntries([
      ['metafore/books/b/a.md', page('Text :mf-insert{req=Z id=1}.')],
      request('Z', { 1: 'z :mf-insert{req=W id=1}' }),
      request('W', { 1: 'w' })
    ]))
    for (const ids of [['Z', 'W'], 'all']) {
      const o = overlay(root, ids)
      assert.deepEqual(o.applied, ['Z'])
      assert.deepEqual(o.left, [{ req: 'W', reason: 'not-after', with: ['Z'] }])
      assert.ok(o.pages.get('b/a.md').includes('Text z :mf-insert{req=W id=1}.'))
    }
  })

  test('an after-chain applies in order; an anchor in an earlier request\'s text needs that request in its own after', () => {
    // C is after B, which is after A, and C's anchor is in A's slot text:
    // C isn't after A itself, so it is not-after A.
    const files = (cAfter) => repo(Object.fromEntries([
      ['metafore/books/b/a.md', page('Text :mf-insert{req=A id=1} and :mf-insert{req=B id=1}.')],
      request('A', { 1: 'a :mf-insert{req=C id=1}' }),
      request('B', { 1: 'b' }, 'after: [A]\n'),
      request('C', { 1: 'c' }, `after: [${cAfter}]\n`)
    ]))
    const chain = overlay(files('B'), ['C'])
    assert.deepEqual(chain.applied, ['A', 'B'])
    assert.deepEqual(chain.left, [{ req: 'C', reason: 'not-after', with: ['A'] }])
    const both = overlay(files('B, A'), ['C'])
    assert.deepEqual(both.applied, ['A', 'B', 'C'])
    assert.ok(both.pages.get('b/a.md').includes('Text a c and b.'))
  })

  describe('with places', () => {
    // A changes a phrase, a paragraph (with C's anchor in its new text),
    // inserts a paragraph, and deletes one; C is after A.
    const body = 'Text :mf-change[old words]{req=A id=1} here.\n\n' +
      ':::mf-change{req=A id=2}\n\nOld para.\n\n:::\n\n' +
      '::mf-insert{req=A id=3}\n\n' +
      ':::mf-delete{req=A id=4}\n\nGone para.\n\n:::\n\n' +
      'Tail.'
    const slots = {
      A: { 1: 'new words', 2: 'New :mf-change[para]{req=C id=1} text.\n', 3: 'Inserted *para*.\n', 4: '' },
      C: { 1: 'paragraph' }
    }
    // yml is a request.yml of slots, each anchored to the text it encloses.
    const yml = (id, anchored, more = '') => [`metafore/requests/${id}/request.yml`,
      `title: ${id}\nchangelog: ${id}\n${more}slots:\n` + Object.entries(slots[id]).map(([n, text]) =>
        `  ${n}:\n` + (anchored[n] ? `    anchored: ${hash(anchored[n])}\n` : '') + (text ? `    text: ${JSON.stringify(text)}\n` : '')).join('')]
    const files = () => repo(Object.fromEntries([
      ['metafore/books/b/a.md', page(body)],
      yml('A', { 1: 'old words', 2: 'Old para.', 4: 'Gone para.' }),
      yml('C', { 1: 'para' }, 'after: [A]\n')
    ]))
    const source = page(body)
    // rendered renders the page with the requests applied, marked, with
    // places, and returns its HTML and the text at each place it names.
    async function rendered () {
      const o = overlay(files(), ['C'], { places: true })
      assert.deepEqual(o.applied, ['A', 'C'])
      const c = catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': o.marked.get('b/a.md') }))
      c.pages.get('a.md').places = o.places.get('b/a.md')
      const r = await render(c, 'a.md', { overlay: {}, places: true })
      assert.deepEqual(r.messages, [])
      const at = (place) => {
        const [, src, start, end] = /^(p|s:[^:]+):(\d+)-(\d+)$/.exec(place)
        const [req, slot] = src.slice(2).split('/')
        return (src === 'p' ? source : slots[req][slot]).slice(start, end)
      }
      return { html: r.html, at }
    }

    test('each text node maps back to its page or slot offsets', async () => {
      const { html, at } = await rendered()
      const spans = [...html.matchAll(/<span data-place="([^"]+)">([^<]*)<\/span>/g)].map((m) => [m[1].replace(/:.*/, ''), m[2]])
      assert.deepEqual(spans, [
        ['p', 'A page'],
        ['p', 'Text '], ['p', 'old words'], ['s', 'new words'], ['p', ' here.'],
        ['p', 'Old para.'],
        ['s', 'New '], ['s', 'para'], ['s', 'paragraph'], ['s', ' text.'],
        ['s', 'Inserted '], ['s', 'para'], ['s', '.'],
        ['p', 'Gone para.'],
        ['p', 'Tail.']
      ])
      for (const [, place, t] of html.matchAll(/<span data-place="([^"]+)">([^<]*)<\/span>/g)) assert.equal(at(place), t, place)
      // The text in C's slot, and around it in A's, maps to the slot it is in.
      assert.match(html, /<span data-place="s:A\/2:0-4">New <\/span><del class="overlay-was" data-req="C" data-place="s:C\/1:0-9"><span data-place="s:A\/2:15-19">para<\/span><\/del>/)
      assert.match(html, /<ins class="overlay-new" data-req="C" title="C" data-place="s:C\/1:0-9"><span data-place="s:C\/1:0-9">paragraph<\/span><\/ins>/)
    })

    test('a change is a <del> and an <ins> with the same slot place; an insert an <ins>, a delete a <del>', async () => {
      const { html } = await rendered()
      // Inline: the old text, then the new.
      assert.match(html, /<del class="overlay-was" data-req="A" data-place="s:A\/1:0-9"><span data-place="p:\d+-\d+">old words<\/span><\/del><ins class="overlay-new" data-req="A" title="A" data-place="s:A\/1:0-9">/)
      // A container: the old blocks, then the new, both with the place of A's slot 2.
      assert.match(html, /<del class="overlay-was" data-req="A" data-place="s:A\/2:0-38">\n?<p data-place="p:\d+-\d+"><span data-place="p:\d+-\d+">Old para\.<\/span><\/p>\n?<\/del>/)
      assert.match(html, /<ins data-place="s:A\/2:0-38">\n?<p data-place="s:A\/2:0-38">/)
      assert.match(html, /<ins data-place="s:A\/3:0-16">\n?<p data-place="s:A\/3:0-16">/)
      assert.match(html, /<div class="overlay-old" data-req="A" data-place="s:A\/4:0-0">.*?<del data-place="s:A\/4:0-0">\n?<p data-place="p:\d+-\d+"><span data-place="p:\d+-\d+">Gone para\.<\/span>/s)
    })

    test('a block that starts or ends with an anchor starts or ends where the anchor is', async () => {
      const edges = 'Lead :mf-insert{req=E id=4} on.\n\n' +
        ':mf-insert{req=E id=1} rest of the page.\n\n' +
        ':mf-change[old]{req=E id=2} more.\n\n' +
        '* Item one.\n\n  :::mf-change{req=E id=3}\n\n  Old item text.\n\n  :::\n'
      const text = page(edges)
      slots.E = { 1: 'New ', 2: 'new', 3: 'New item text.\n', 4: 'in' }
      const root = repo(Object.fromEntries([
        ['metafore/books/b/a.md', text],
        yml('E', { 2: 'old', 3: 'Old item text.' })
      ]))
      const o = overlay(root, ['E'], { places: true })
      const c = catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': o.marked.get('b/a.md') }))
      c.pages.get('a.md').places = o.places.get('b/a.md')
      const r = await render(c, 'a.md', { overlay: {}, places: true })
      const blocks = [...r.html.matchAll(/<(p|li) data-place="p:(\d+)-(\d+)">/g)].map((m) => [m[1], text.slice(m[2], m[3])])
      assert.deepEqual(blocks, [
        ['p', 'Lead :mf-insert{req=E id=4} on.'],
        ['p', ':mf-insert{req=E id=1} rest of the page.'],
        ['p', ':mf-change[old]{req=E id=2} more.'],
        ['li', '* Item one.\n\n  :::mf-change{req=E id=3}\n\n  Old item text.\n\n  :::'],
        ['p', 'Item one.'],
        ['p', 'Old item text.']
      ])
    })

    test('every text node in the fixture names its text, in a list item and a line too', async () => {
      const o = overlay(ROOT, 'all', { places: true })
      for (const [p, req] of [['architecture/plan.md', 'COV-1002'], ['architecture/guide.md', 'COV-1003']]) {
        const c = catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': o.marked.get(p) }))
        c.pages.get('a.md').places = o.places.get(p)
        const r = await render(c, 'a.md', { overlay: {}, places: true })
        const own = fs.readFileSync(path.join(ROOT, 'metafore/books', p), 'utf8')
        const spans = [...r.html.matchAll(/<span data-place="(p|s:([^/]+)\/([^:]+)):(\d+)-(\d+)">([^<]*)<\/span>/g)]
        assert.ok(spans.some((m) => m[2] === req), p)
        for (const [, src, req, slot, start, end, t] of spans) {
          const from = src === 'p' ? own : o.requests.get(req).slots.get(slot).text
          // A line break in the slot's text is a line break with the list
          // item's indent in the page, and a request left out shows no anchor.
          assert.equal(strip(from.slice(start, end)).replace(/\s+/g, ' '), t.replace(/\s+/g, ' '), `${p} ${src}`)
        }
      }
    })

    test('the text applied is the same, and the site build marks no change\'s old text', async () => {
      const root = files()
      const [plain, placed] = [overlay(root, ['C']), overlay(root, ['C'], { places: true })]
      assert.deepEqual(placed.pages, plain.pages)
      assert.equal(plain.places, undefined)
      assert.doesNotMatch(plain.marked.get('b/a.md'), /slot=|kind=was/)
      const c = catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': plain.marked.get('b/a.md') }))
      const r = await render(c, 'a.md', { overlay: {} })
      assert.doesNotMatch(r.html, /data-place|overlay-was|old words|Old para/)
    })
  })

  test('a code span in a request\'s text in a line renders as it is written', async () => {
    const root = repo(Object.fromEntries([
      ['metafore/books/b/nav.md', '* [](a.md)\n'],
      ['metafore/books/b/a.md', page('Text :mf-insert{req=R id=1} and :mf-insert{req=R id=2} end.')],
      request('R', { 1: 'use `a]` here', 2: 'see [note `[x]`' })
    ]))
    const o = overlay(root, ['R'])
    const c = catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': o.marked.get('b/a.md') }))
    const r = await render(c, 'a.md', { overlay: {} })
    assert.deepEqual(r.messages, [])
    assert.match(r.html, /<code>a\]<\/code>/)
    assert.match(r.html, /see \[note <code>\[x\]<\/code>/)
  })

  test('a request\'s text in a line that is only a code span with a bracket is still marked', async () => {
    const root = repo(Object.fromEntries([
      ['metafore/books/b/nav.md', '* [](a.md)\n'],
      ['metafore/books/b/a.md', page('Text :mf-insert{req=R id=1} end.')],
      request('R', { 1: '`a]`' })
    ]))
    const o = overlay(root, ['R'])
    const c = catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': o.marked.get('b/a.md') }))
    const r = await render(c, 'a.md', { overlay: {} })
    assert.deepEqual(r.messages, [])
    assert.match(r.html, /Text <ins class="overlay-new" data-req="R"[^>]*><\/ins><code>a\]<\/code> end\./)
  })

  test('a character reference already in a request\'s text in a line renders the same marked and applied', async () => {
    for (const slot of ['write &#91;x](y) here', 'a &#38; b', 'see [x](http://a/&#91;) ok', '<span title="&#91;">x</span> ]']) {
      const root = repo(Object.fromEntries([
        ['metafore/books/b/nav.md', '* [](a.md)\n'],
        ['metafore/books/b/a.md', page('Text :mf-insert{req=R id=1} end.')],
        request('R', { 1: slot })
      ]))
      const o = overlay(root, ['R'])
      assert.ok(o.pages.get('b/a.md').includes(`Text ${slot} end.`), slot)
      const html = async (text, opts) => {
        const r = await render(catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': text })), 'a.md', opts)
        return r.html.match(/<p>Text .* end\.<\/p>/s)[0].replace(/<\/?ins[^>]*>/g, '')
      }
      assert.equal(await html(o.marked.get('b/a.md'), { overlay: {} }), await html(o.pages.get('b/a.md'), {}), slot)
    }
  })
})

describe('plugins/overlay.js: the markers in the render', () => {
  // html builds the fixture's site with All requests, and returns a reader of
  // its pages and its messages.
  async function build (buildName) {
    const out = tmp()
    const r = await site({ books: [{ dir: BOOK, branches: [{ version: 'next' }] }], build: buildName, out, requests: 'all', pagefind: async () => [] })
    const read = (p) => fs.readFileSync(path.join(out, 'architecture/next', p), 'utf8')
    const has = (p) => fs.existsSync(path.join(out, 'architecture/next', p))
    return { ...r, read, has }
  }

  for (const buildName of ['team', 'customer']) {
    test(`a request's text and its removed blocks are marked with its name, in the ${buildName} layout`, async () => {
      const r = await build(buildName)
      assert.deepEqual(r.messages.filter((m) => m.level === 'error'), [])
      assert.deepEqual(r.messages.map((m) => [m.file, m.message]), [
        ['metafore/requests/COV-1001', 'left out of the requests applied: it is in conflict with COV-1000'],
        ['metafore/requests/COV-1004', 'left out of the requests applied: it is after COV-1001, left out']
      ])
      const plan = r.read('plan.html')
      const nav = (id, title) => `<div class="change-nav"><span class="change-name">${id}: ${title}</span></div>`
      assert.ok(plan.includes(`<div class="overlay-new" data-req="COV-1000">${nav('COV-1000', 'Improve ADR 0001')}<ins><ul>\n<li>A live run on an API-key principal,\nto measure cost per session and check prompt caching ` +
        '<ins class="overlay-new" data-req="COV-1002" title="COV-1002: Fewer strategies">from two</ins> different strategies.</li>\n</ul></ins></div>'), plan)
      assert.ok(plan.includes(`<div class="overlay-old" data-req="COV-1000">${nav('COV-1000', 'Improve ADR 0001')}<del><ul>\n<li>A per-role check of the tooling gap.</li>\n</ul></del></div>`), plan)
      assert.ok(plan.includes('<ins class="overlay-new" data-req="fixes" title="fixes: Fixes">weekly reviews</ins>'), plan)
      assert.doesNotMatch(plan, /overlay\{|mf-|::/)
      assert.match(r.read('guide.html'), /<li>\n<p>Step one\.<\/p>\n<div class="overlay-new" data-req="COV-1003">.*<ins>\n?<p>See the new page\.<\/p>\n?<\/ins><\/div>\n<\/li>/s)
      // The new page is in, with its nav entry; the removed page is out.
      assert.ok(r.has('new-page.html'))
      assert.equal(r.has('old.html'), false)
      assert.match(plan, /href="new-page.html"/)
      assert.doesNotMatch(plan, /href="old.html"/)
    })
  }

  test('cli.js --requests all writes a Requests page that links each request\'s pages', () => {
    const out = tmp()
    execFileSync(process.execPath, [CLI, '--out', out, '--root', ROOT, '--branch', 'HEAD=next', '--tree', 'goal', '--requests', 'all', 'metafore/books/architecture'])
    const requests = fs.readFileSync(path.join(out, 'architecture/goal/requests.html'), 'utf8')
    const section = (id) => requests.slice(requests.indexOf(`<h2 id="${id.toLowerCase()}`), requests.indexOf('</ul>', requests.indexOf(`<h2 id="${id.toLowerCase()}`)))
    assert.match(section('COV-1000'), /<h2[^>]*>COV-1000: Improve ADR 0001<\/h2>\n<p>Updated the prerequisites for ADR 0001<\/p>/)
    assert.match(section('COV-1000'), /<li>Old \(removed\)<\/li>/)
    assert.doesNotMatch(section('COV-1000'), /old\.html|nav\.html/)
    assert.match(section('COV-1000'), /<li><a href="plan.html">Plan<\/a><\/li>/)
    assert.match(section('COV-1002'), /<li><a href="plan.html">Plan<\/a><\/li>/)
    assert.match(section('COV-1003'), /<li><a href="guide.html">Guide<\/a><\/li>\n<li><a href="new-page.html">New page<\/a> \(new\)<\/li>/)
    assert.match(section('fixes'), /<h2[^>]*>fixes: Fixes<\/h2>\n<p>Fixed typos and wording<\/p>\n<ul>\n<li><a href="plan.html">Plan<\/a><\/li>/)
    assert.doesNotMatch(requests, /COV-1001|COV-1004/)
    // The Goal pages link the Requests page from their nav; Next, built without requests, has none.
    assert.match(fs.readFileSync(path.join(out, 'architecture/goal/plan.html'), 'utf8'), /<a href="requests.html">Requests<\/a>/)
    assert.equal(fs.existsSync(path.join(out, 'architecture/next/requests.html')), false)
    assert.doesNotMatch(fs.readFileSync(path.join(out, 'architecture/next/plan.html'), 'utf8'), /requests\.html/)
  })

  // requestsRoot is a repository whose book b has a team-only page t.md, a
  // team-only page tgone.md, gone.md, an excluded notes/n.md and a stray
  // old/nav.md, and whose requests are: R, with a two-line title and
  // changelog, which changes t.md and removes the rest; and S, which adds a
  // page to another book only.
  function requestsRoot () {
    const root = tmp()
    const files = {
      'metafore/books/b/book.yml': 'name: b\ntitle: B\nexclude: [notes]\n',
      'metafore/books/b/nav.md': '* [](a.md)\n* [](t.md)\n',
      'metafore/books/b/a.md': page('A.', { title: 'A' }),
      'metafore/books/b/t.md': page('T.', { front: 'internal: true\n', title: 'T' }),
      'metafore/books/b/gone.md': page('Gone.', { title: 'Gone' }),
      'metafore/books/b/tgone.md': page('Team gone.', { front: 'internal: true\n', title: 'Team gone' }),
      'metafore/books/b/notes/n.md': page('Excluded.', { title: 'Excluded' }),
      'metafore/books/b/old/nav.md': '* [](../a.md)\n',
      'metafore/requests/R/b/t.md': page('T, changed.', { front: 'internal: true\n', title: 'T' }),
      'metafore/requests/S/other/x.md': page('X.', { title: 'X' })
    }
    for (const [p, text] of Object.entries(files)) {
      fs.mkdirSync(path.dirname(path.join(root, p)), { recursive: true })
      fs.writeFileSync(path.join(root, p), text)
    }
    const removes = ['gone.md', 'tgone.md', 'notes/n.md', 'old/nav.md'].map((p) => `  b/${p}: ${pageHash(files[`metafore/books/b/${p}`])}\n`).join('')
    fs.writeFileSync(path.join(root, 'metafore/requests/R/request.yml'), `title: "Two\\nlines"\nchangelog: "Big\\n==="\nremoves:\n${removes}`)
    fs.writeFileSync(path.join(root, 'metafore/requests/S/request.yml'), 'title: Elsewhere\nchangelog: Adds a page to another book\n')
    return root
  }

  test('the Requests page lists only the pages the book published, and a request that changes none', async () => {
    const root = requestsRoot()
    for (const buildName of ['team', 'customer']) {
      const out = tmp()
      const r = await site({ books: [{ dir: path.join(root, 'metafore/books/b'), branches: [{ version: 'goal' }] }], build: buildName, out, requests: 'all', pagefind: async () => [] })
      assert.deepEqual(r.messages.filter((m) => m.level === 'error'), [], buildName)
      const requests = fs.readFileSync(path.join(out, 'b/goal/requests.html'), 'utf8')
      const section = (id) => requests.slice(requests.indexOf(`<h2 id="${id.toLowerCase()}`)).split('<h2')[1]
      // A multi-line title or changelog is one line.
      assert.match(section('R'), /^ id="r-two-lines">R: Two lines<\/h2>\n<p>Big ===<\/p>/, buildName)
      assert.equal(requests.split('<h1').length, 2, buildName)
      assert.doesNotMatch(section('R'), /Excluded|nav/, buildName)
      if (buildName === 'team') assert.match(section('R'), /<li>Gone \(removed\)<\/li>\n<li><a href="t.html">T<\/a><\/li>\n<li>Team gone \(removed\)<\/li>/)
      else assert.match(section('R'), /<ul>\n<li>Gone \(removed\)<\/li>\n<\/ul>/)
      assert.match(section('S'), /<p>Adds a page to another book<\/p>\n<p>It changes no page in this book\.<\/p>/, buildName)
    }
  })

  test('a book with a page of its own where the Requests page goes is an error', async () => {
    const root = tmp()
    const dir = path.join(root, 'metafore/books/b')
    fs.mkdirSync(dir, { recursive: true })
    for (const [p, text] of Object.entries({ 'book.yml': 'name: b\ntitle: B\n', 'nav.md': '* [](requests.md)\n', 'requests.md': page('Mine.') })) fs.writeFileSync(path.join(dir, p), text)
    const r = await site({ books: [{ dir, branches: [{ version: 'goal' }] }], out: tmp(), requests: 'all', pagefind: async () => [] })
    assert.deepEqual(r.messages.filter((m) => m.level === 'error').map((m) => [m.file, m.message]), [
      ['requests.md', 'the Requests page goes here, in a build with requests applied: rename this page']
    ])
  })

  test('without the overlay option, a marker is an unknown directive', async () => {
    const c = catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': page('::overlay{req=A kind=new}\nNew.\n::overlay-end\n\nA :overlay[word]{req=A}.') }))
    const r = await render(c, 'a.md')
    assert.deepEqual(r.messages.map((m) => m.message), [
      'unknown directive: ::overlay{req=A kind=new}',
      'unknown directive: ::overlay-end',
      'unknown directive: :overlay[word]{req=A}'
    ])
    const marked = await render(c, 'a.md', { overlay: {} })
    assert.deepEqual(marked.messages, [])
    assert.match(marked.html, /<div class="overlay-new" data-req="A"><div class="change-nav"><span class="change-name">A<\/span><\/div><ins>\n?<p>New\.<\/p>\n?<\/ins><\/div>/)
    assert.match(marked.html, /<ins class="overlay-new" data-req="A" title="A">word<\/ins>/)
  })

  test('a book outside metafore/books/ can\'t take the requests', async () => {
    const r = await site({ books: [{ dir: book({ 'nav.md': '* [](a.md)\n', 'a.md': page('A.') }), branches: [{ version: 'next' }] }], out: tmp(), requests: 'all', pagefind: async () => [] })
    assert.equal(r.errors, 1)
    assert.match(r.messages[0].message, /^skipped: requests need a book in metafore\/books\//)
  })

  test('cli.js --requests builds the site with the requests applied', () => {
    const out = tmp()
    const stdout = execFileSync(process.execPath, [CLI, '--out', out, '--customer', '--root', ROOT, '--tree', 'next', '--requests', 'COV-1002,fixes', 'metafore/books/architecture']).toString()
    assert.match(stdout, /wrote the customer site/)
    const plan = fs.readFileSync(path.join(out, 'architecture/next/plan.html'), 'utf8')
    assert.match(plan, /data-req="COV-1002"/)
    assert.match(plan, /data-req="fixes"/)
    assert.equal(fs.existsSync(path.join(out, 'architecture/next/new-page.html')), false)
  })

  test('cli.js builds --tree with the requests after the --branch versions, and Goal isn\'t compared with Next', () => {
    const out = tmp()
    const stdout = execFileSync(process.execPath, [CLI, '--out', out, '--root', ROOT, '--branch', 'HEAD=next', '--tree', 'goal', '--requests', 'all', 'metafore/books/architecture']).toString()
    assert.match(stdout, /wrote the team site of metafore\/books\/architecture \(next, goal\)/)
    assert.doesNotMatch(stdout, /^error/m)
    assert.doesNotMatch(fs.readFileSync(path.join(out, 'architecture/next/plan.html'), 'utf8'), /data-req=/)
    const plan = fs.readFileSync(path.join(out, 'architecture/goal/plan.html'), 'utf8')
    assert.match(plan, /data-req="COV-1000"/)
    assert.doesNotMatch(plan, /change-site|Not marked/)
  })
})
