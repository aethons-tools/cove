import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { describe, test } from 'node:test'
import { catalog, compareBook, render } from '../index.js'
import { comparePage } from '../changes/compare.js'
import { FIXTURE, page } from './helpers.js'

// The fixture book on goal: the fixture with fixture-goal/ written over it
// and secret.md removed (its nav.md no longer lists it).
const GOAL = fileURLToPath(new URL('fixture-goal', import.meta.url))

// goalBook returns goal's fixture in a temporary folder, with files
// ({path: text, or null to remove it}) written over it.
function goalBook (files = {}) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bookbuild-goal-'))
  process.on('exit', () => fs.rmSync(dir, { recursive: true, force: true }))
  fs.cpSync(FIXTURE, dir, { recursive: true })
  fs.cpSync(GOAL, dir, { recursive: true })
  for (const [p, text] of Object.entries({ 'secret.md': null, ...files })) {
    if (text === null) fs.rmSync(path.join(dir, p))
    else fs.writeFileSync(path.join(dir, p), text)
  }
  return catalog(dir)
}

const base = catalog(FIXTURE)
const errors = (r) => r.messages.filter((m) => m.level === 'error').map((m) => m.message)

// renderAll renders every page of goal with its compared text and the book's
// comparison.
async function renderAll (goal, book) {
  const out = new Map()
  for (const p of goal.pages.keys()) {
    out.set(p, await render(goal, p, { build: 'team', compare: { text: base.pages.get(p)?.text ?? null, book } }))
  }
  return out
}

describe('goal\'s changes on the fixture book', () => {
  const goal = goalBook()
  const book = compareBook(goal, base)

  test('every mark kind marks a difference, so the book has no messages', async () => {
    assert.deepEqual(book.messages, [])
    for (const [p, r] of await renderAll(goal, book)) assert.deepEqual(r.messages, [], p)
  })

  test('the sites are in nav order, numbered by change', () => {
    assert.deepEqual(book.sites.map(({ file, anchor, change, n, of, title }) => ({ file, anchor, change, n, of, title })), [
      { file: 'guide.md', anchor: 'change-cov-2-1', change: 'COV-2', n: 1, of: 2, title: 'The guide' },
      { file: 'guide.md', anchor: 'change-cov-2-2', change: 'COV-2', n: 2, of: 2, title: 'The guide' },
      { file: 'news.md', anchor: 'change-cov-3-1', change: 'COV-3', n: 1, of: 1, title: 'News' },
      { file: 'conventions/index.md', anchor: 'change-cov-1-1', change: 'COV-1', n: 1, of: 1, title: 'Conventions' }
    ])
    assert.deepEqual(book.removed, [{ change: 'COV-3', path: 'secret.md' }])
    assert.deepEqual(book.changes.map((c) => [c.id, c.slug, c.sites.length, c.removed]), [
      ['COV-1', 'cov-1-conventions-in-lists', 1, []],
      ['COV-2', 'cov-2-a-shorter-set-up', 2, []],
      ['COV-3', 'cov-3-news-instead-of-secrets', 1, ['secret.md']]
    ])
    assert.deepEqual([...book.pages].map(([p, r]) => [p, r.status]), [
      ['conventions/index.md', 'changed'], ['guide.md', 'changed'], ['news.md', 'new']
    ])
  })

  test('a :::change container: the old text, the new text marked, the links', async () => {
    const r = await render(goal, 'guide.md', { compare: { text: base.pages.get('guide.md').text, book } })
    assert.deepEqual(r.sites.map((s) => [s.change, s.anchor]), [['COV-2', 'change-cov-2-1'], ['COV-2', 'change-cov-2-2']])
    assert.match(r.html, new RegExp(
      '<h2 id="set-up">Set up</h2>\n' +
      '<div class="change-site" id="change-cov-2-1"><div class="change-nav">' +
      '<a class="change-name" href="changes.html#cov-2-a-shorter-set-up">COV-2: A shorter set-up</a>' +
      '<span class="change-count">1 of 2</span><span class="change-prev"></span>' +
      '<a class="change-next" href="guide.html#change-cov-2-2">Next ›</a></div>' +
      '<div class="change-old"><div class="change-label">Old</div><p>Back to the <a href="index.html">start</a>.</p></div></div>\n' +
      '<div class="change-new"><p>Back to the <a href="index.html">start</a>, then read the <a href="news.html">news</a>.</p></div>'))
  })

  test('a ::change line: the removed text, where it was', async () => {
    const r = await render(goal, 'guide.md', { compare: { text: base.pages.get('guide.md').text, book } })
    assert.match(r.html, new RegExp(
      '<h2 id="team-notes">Team notes</h2>\n' +
      '<div class="change-site" id="change-cov-2-2">.*<span class="change-count">2 of 2</span>' +
      '<a class="change-prev" href="guide.html#change-cov-2-1">‹ Previous</a><span class="change-next"></span></div>' +
      '<div class="change-old"><div class="change-label">Old</div><p>Ask in the team\'s channel.</p></div>' +
      '<p class="change-gone">Removed here; nothing replaces it.</p></div>\n<div class="internal">'))
  })

  test('change: in front matter marks a new page, and a changed one', async () => {
    const news = await render(goal, 'news.md', { compare: { text: null, book } })
    assert.match(news.html, /^<h1 id="news">News<\/h1>\n<div class="change-site" id="change-cov-3-1">.*This page is new\.<\/p><\/div><\/div>\n<div class="change-new"><p>The guide/)
    const conventions = await render(goal, 'conventions/index.md', { compare: { text: base.pages.get('conventions/index.md').text, book } })
    assert.match(conventions.html, /<a class="change-name" href="\.\.\/changes\.html#cov-1-conventions-in-lists">/)
    assert.match(conventions.html, /<div class="change-old"><div class="change-label">Old<\/div><p>Headings are in sentence case\.<\/p><\/div><\/div>\n<div class="change-new"><ul>/)
  })

  test('the Changes page ends each section with its sites and removed pages', async () => {
    const r = await render(goal, 'changes.md', { compare: { text: null, book } })
    assert.deepEqual(r.messages, [])
    assert.match(r.html, /The guide's set-up is shorter\.<\/p>\n<ul class="change-sites"><li><a href="guide\.html#change-cov-2-1">The guide<\/a> \(1\)<\/li><li><a href="guide\.html#change-cov-2-2">The guide<\/a> \(2\)<\/li><\/ul>/)
    assert.match(r.html, /<ul class="change-sites"><li><a href="news\.html#change-cov-3-1">News<\/a> \(1\)<\/li><li>Removed page: <code>secret\.md<\/code><\/li><\/ul>$/)
    assert.doesNotMatch(r.html, /Not marked|::change/)
  })

  test('an old heading takes no slug from the page', async () => {
    const text = (heading) => page(`## ${heading}\n\nText.\n`, { front: 'change: COV-1\n' })
    const r = await render(goalBook({ 'guide.md': text('Set up again') }), 'guide.md', { compare: { text: text('Set up') } })
    assert.match(r.html, /<h2 id="change-cov-1-1-old-1">Set up<\/h2>/)
    assert.match(r.html, /<h2 id="set-up-again">Set up again<\/h2>/)
  })

  test('an old heading inside a container takes no slug from the page either', async () => {
    const r = await render(goalBook({ 'guide.md': page('## Set up\n\nNew.\n', { front: 'change: COV-1\n' }) }), 'guide.md',
      { compare: { text: page(':::internal\n## Set up\n\nOld.\n:::\n') } })
    assert.match(r.html, /<h2 id="change-cov-1-1-old-1">Set up<\/h2>/)
    assert.match(r.html, /<h2 id="set-up">Set up<\/h2>/)
  })

  test('a new page of front matter only is new, with nothing removed', async () => {
    const r = await render(goalBook({ 'news.md': '---\nchange: COV-3\n---\n' }), 'news.md', { compare: { text: null } })
    assert.match(r.html, /This page is new\./)
    assert.doesNotMatch(r.html, /change-gone|Removed here/)
  })

  test('a ::change line between two sites of one change: each box before its own text', async () => {
    const old = page('A.\n\nX.\n\nB.\n\nC.\n')
    const text = page(':::change{id=COV-1}\nA2.\n:::\n\n::change{id=COV-2}\n\n:::change{id=COV-1}\nB2.\n:::\n\nC.\n')
    const r = await render(goalBook({ 'guide.md': text }), 'guide.md', { compare: { text: old } })
    assert.deepEqual(r.messages, [])
    assert.deepEqual(r.sites.map((s) => s.anchor), ['change-cov-1-1', 'change-cov-2-1', 'change-cov-1-2'])
    const order = [...r.html.matchAll(/<div class="change-site" id="([^"]+)"|<p>(A2|B2|C)\.<\/p>/g)].map((m) => m[1] ?? m[2])
    assert.deepEqual(order, ['change-cov-1-1', 'A2', 'change-cov-2-1', 'change-cov-1-2', 'B2', 'C'])
    // The old text goes with the ::change line; the boxes say so, not that nothing was there.
    assert.match(r.html, /id="change-cov-2-1">.*<p>A\.<\/p><p>X\.<\/p><p>B\.<\/p><\/div><p class="change-gone">Removed or replaced here: the new text around it is another change's\.<\/p><\/div>/)
    assert.match(r.html, /id="change-cov-1-1">.*?<div class="change-old change-none"><div class="change-label">Old<\/div><p>The text it replaces is under <a href="#change-cov-2-1">COV-2: A shorter set-up<\/a>\.<\/p><\/div><\/div>/)
    assert.doesNotMatch(r.html, /Nothing: the text below is new|nothing replaces it/)
  })

  test('without compare, the marks render as their content', async () => {
    const r = await render(goal, 'guide.md')
    assert.equal(r.sites, undefined)
    assert.doesNotMatch(r.html, /change/)
  })
})

describe('marks and the Changes page', () => {
  const unmarkedIndex = base.pages.get('index.md').text.replace('A note.', 'A note, changed.')

  test('a difference with no mark is an error', async () => {
    const goal = goalBook({ 'index.md': unmarkedIndex })
    const book = compareBook(goal, base)
    const r = await render(goal, 'index.md', { compare: { text: base.pages.get('index.md').text, book } })
    assert.deepEqual(errors(r), ['changed text with no mark: "A note, changed."'])
    assert.deepEqual(book.pages.get('index.md').messages, [{ level: 'error', file: 'index.md', line: 21, message: 'changed text with no mark: "A note, changed."' }])
  })

  test('removed text and a new page with no mark are errors', async () => {
    const guide = fs.readFileSync(path.join(GOAL, 'guide.md'), 'utf8').replace('::change{id=COV-2}\n\n', '')
    const goal = goalBook({ 'guide.md': guide, 'news.md': '---\n---\n# News\n' })
    const book = compareBook(goal, base)
    assert.deepEqual(book.pages.get('guide.md').messages, [
      { level: 'error', file: 'guide.md', line: 14, message: 'removed text with no mark: put a `::change{id=<change>}` line where it was ("Ask in the team\'s channel.")' }
    ])
    assert.deepEqual(book.pages.get('news.md').messages.map((m) => m.message), ['a new page with no mark: give it `change: <change>` in its front matter'])
    // COV-3 keeps its removed page.
    assert.deepEqual(book.messages, [])
  })

  test('with unmarked show, a difference with no mark is listed under Not marked', async () => {
    const goal = goalBook({ 'index.md': unmarkedIndex })
    const book = compareBook(goal, base, { unmarked: 'show' })
    assert.deepEqual(book.messages, [])
    const notMarked = book.changes.at(-1)
    assert.deepEqual([notMarked.id, notMarked.title, notMarked.sites.map((s) => s.anchor)], ['unmarked', 'Not marked', ['change-unmarked-1']])
    const index = await render(goal, 'index.md', { compare: { text: base.pages.get('index.md').text, book } })
    assert.deepEqual(index.messages, [])
    assert.match(index.html, /<a class="change-name" href="changes\.html#not-marked">Not marked<\/a>/)
    const changes = await render(goal, 'changes.md', { compare: { text: null, book } })
    assert.match(changes.html, /<h2 id="not-marked">Not marked<\/h2>\n<p>Differences with no change mark yet.*<\/p>\n<ul class="change-sites"><li><a href="index\.html#change-unmarked-1">Fixture book<\/a> \(1\)<\/li><\/ul>$/)
  })

  test('a removed page with no mark is an error, or Not marked with show', () => {
    const changes = fs.readFileSync(path.join(GOAL, 'changes.md'), 'utf8').replace('::change{id=COV-3 removed=secret.md}\n', '')
    const goal = goalBook({ 'changes.md': changes })
    assert.deepEqual(compareBook(goal, base).messages, [
      { level: 'error', file: 'changes.md', line: 1, message: 'secret.md is only in the compared version: list it with ::change{id=<change> removed=secret.md} in its change\'s section' }
    ])
    const shown = compareBook(goal, base, { unmarked: 'show' })
    assert.deepEqual(shown.messages, [])
    assert.deepEqual(shown.changes.at(-1).removed, ['secret.md'])
  })

  test('a mark that names no section, and a section with no site, are errors', () => {
    const goal = goalBook({ 'news.md': '---\nchange: COV-9\n---\n# News\n' })
    assert.deepEqual(compareBook(goal, base).messages, [
      { level: 'error', file: 'news.md', line: 2, message: 'the mark COV-9 names no section of changes.md' }
    ])
    const changes = fs.readFileSync(path.join(GOAL, 'changes.md'), 'utf8') + '\n## COV-4: Shipped\n\nDone.\n'
    assert.deepEqual(compareBook(goalBook({ 'changes.md': changes }), base).messages, [
      { level: 'error', file: 'changes.md', line: 21, message: 'COV-4 has no change site: if it shipped, drop its section' }
    ])
    assert.deepEqual(compareBook(goalBook({ 'changes.md': changes }), base, { unmarked: 'show' }).messages.map((m) => m.level), ['warning'])
  })
})

describe('comparePage', () => {
  const text = (body, front = '') => page(body, { front })

  test('a block that differs only by its mark is no difference', () => {
    const r = comparePage(text(':::change{id=COV-1}\nOne.\n:::\n\nTwo.\n\n::change{id=COV-1}\n'), text('One.\n\nTwo.\n'))
    assert.equal(r.status, undefined)
    assert.deepEqual([r.sites, r.blocks, r.removed, r.messages], [[], [], [], []])
  })

  test('returns the new and changed blocks and where text was removed, with their offsets', () => {
    const goal = text('One.\n\nTwo, changed.\n\nNew.\n\nFour.\n')
    const r = comparePage(goal, text('One.\n\nTwo.\n\nThree.\n\nFour.\n\nFive.\n'), { unmarked: 'show' })
    assert.deepEqual(r.blocks.map((b) => [goal.slice(b.start, b.end), b.kind, b.change]), [
      ['Two, changed.', 'changed', 'unmarked'],
      ['New.', 'changed', 'unmarked']
    ])
    assert.deepEqual(r.removed, [{ offset: goal.length, line: 13 }])
  })

  test('a container marks a section\'s blocks, and a front matter change the rest', () => {
    const r = comparePage(text(':::change{id=COV-2}\n## New\n\nA.\n:::\n\nB.\n', 'change: COV-1\n'), text('Z.\n'))
    assert.deepEqual(r.blocks.map((b) => b.change), ['COV-2', 'COV-2', 'COV-1'])
    assert.deepEqual(r.sites.map((s) => [s.anchor, s.old.length, s.inserted.length]), [['change-cov-2-1', 1, 2], ['change-cov-1-1', 0, 1]])
  })

  test('a mark with no id is an error', () => {
    assert.deepEqual(comparePage(text('::change\n'), text('').replace(/\n\n\n$/, '\n')).messages, [
      { level: 'error', line: 5, message: 'a change mark with no id: give it {id=<change>}' }
    ])
  })

  test('unmarked must be error or show', () => {
    assert.throws(() => comparePage('', '', { unmarked: 'warn' }), /unmarked must be error or show/)
  })
})
