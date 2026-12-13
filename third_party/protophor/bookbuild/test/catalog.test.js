import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { test } from 'node:test'
import { catalog } from '../index.js'
import { hash } from '../requests/model.js'
import { overlay } from '../requests/overlay.js'
import { book, FIXTURE, page } from './helpers.js'

test('catalog reads the fixture book', () => {
  const c = catalog(FIXTURE)
  assert.deepEqual(c.book, {
    name: 'fixture',
    title: 'Fixture book',
    label: '',
    nav: ['nav.md', 'team/nav.md'],
    internal_areas: ['team'],
    exclude: ['notes']
  })
  assert.deepEqual([...c.pages.keys()], ['conventions/index.md', 'guide.md', 'index.md', 'secret.md', 'team/runbook.md'])
  assert.deepEqual([...c.files.keys()], ['attachments/mock.html', 'images/pic.png'])
  const index = c.pages.get('index.md')
  assert.equal(index.id, 'ROOT/index')
  assert.equal(index.title, 'Fixture book')
  assert.deepEqual(index.front.conventions, ['sentence-case'])
  assert.equal(c.pages.get('guide.md').id, 'guide')
  assert.equal(c.pages.get('guide.md').front.updated, '2026-12-11')
  assert.deepEqual(c.files.get('images/pic.png').read(), fs.readFileSync(path.join(FIXTURE, 'images/pic.png')))
  assert.deepEqual(c.nav, [
    {
      file: 'nav.md',
      area: '',
      items: [
        { title: 'Fixture book', path: 'index.md', items: [] },
        {
          title: 'Guides',
          items: [
            { title: 'The guide', path: 'guide.md', items: [] },
            { title: 'The secret page', path: 'secret.md', items: [] }
          ]
        },
        { title: 'Conventions', path: 'conventions/index.md', items: [] }
      ]
    },
    { file: 'team/nav.md', area: 'team', items: [{ title: 'The runbook', path: 'team/runbook.md', items: [] }] }
  ])
  assert.deepEqual(c.messages, [])
})

test('catalog warns of a page no nav.md lists, but not of changes.md', () => {
  const c = catalog(book({
    'nav.md': '* [](a.md)\n* [Gone](gone.md)\n',
    'a.md': page('A.'),
    'b.md': page('B.'),
    'changes.md': page('Changes.')
  }))
  assert.deepEqual(c.messages, [
    { level: 'error', file: 'nav.md', line: 2, message: "nav entry for a page that isn't there: gone.md" },
    { level: 'warning', file: 'b.md', line: 1, message: 'no nav.md lists this page' }
  ])
})

test('catalog leaves out a nav item that holds only request inserts, which the request fills', () => {
  const root = book({
    'metafore/books/b/book.yml': 'name: b\ntitle: B\n',
    'metafore/books/b/nav.md': '* [](a.md)\n* ::mf-insert{req=R id=1}\n* :mf-insert{req=R id=2}\n',
    'metafore/books/b/a.md': page('A.', { title: 'A' }),
    'metafore/books/b/b.md': page('B.', { title: 'B' }),
    'metafore/requests/R/request.yml': 'title: R\nchangelog: R\nslots:\n  1:\n    text: "[](b.md)"\n  2:\n    text: "Plain"\n'
  })
  const asIs = catalog(path.join(root, 'metafore/books/b'))
  assert.deepEqual(asIs.nav[0].items, [
    { title: 'A', path: 'a.md', items: [] }
  ])
  const o = overlay(root, ['R'])
  assert.deepEqual(o.applied, ['R'])
  const goal = catalog(book({ 'nav.md': o.pages.get('b/nav.md'), 'a.md': o.pages.get('b/a.md'), 'b.md': o.pages.get('b/b.md') }))
  assert.deepEqual(goal.nav[0].items, [
    { title: 'A', path: 'a.md', items: [] },
    { title: 'B', path: 'b.md', items: [] },
    { title: 'Plain', items: [] }
  ])
})

test('catalog leaves out a nav item a request empties with a change', () => {
  const root = book({
    'metafore/books/b/book.yml': 'name: b\ntitle: B\n',
    'metafore/books/b/nav.md': '* [](a.md)\n* :mf-change[[](x.md)]{req=R id=1}\n',
    'metafore/books/b/a.md': page('A.', { title: 'A' }),
    'metafore/books/b/x.md': page('X.', { title: 'X' }),
    'metafore/requests/R/request.yml': `title: R\nchangelog: R\nslots:\n  1:\n    anchored: ${hash('[](x.md)')}\n    text: ""\n`
  })
  const asIs = catalog(path.join(root, 'metafore/books/b'))
  assert.deepEqual(asIs.nav[0].items, [
    { title: 'A', path: 'a.md', items: [] },
    { title: 'X', path: 'x.md', items: [] }
  ])
  const o = overlay(root, ['R'])
  assert.deepEqual(o.applied, ['R'])
  const goal = catalog(book({ 'nav.md': o.pages.get('b/nav.md'), 'a.md': o.pages.get('b/a.md'), 'x.md': o.pages.get('b/x.md') }))
  assert.deepEqual(goal.nav[0].items, [
    { title: 'A', path: 'a.md', items: [] }
  ])
})

test('catalog keeps a nav item whose head is request inserts but that holds a list', () => {
  const c = catalog(book({ 'nav.md': '* ::mf-insert{req=R id=1}\n  * [](a.md)\n', 'a.md': page('A.', { title: 'A' }) }))
  assert.deepEqual(c.nav[0].items, [
    { title: '', items: [{ title: 'A', path: 'a.md', items: [] }] }
  ])
})

test('catalog leaves out a nav item whose sub-list holds only request inserts', () => {
  const c = catalog(book({ 'nav.md': '* [](a.md)\n* ::mf-insert{req=R id=1}\n  * ::mf-insert{req=R id=2}\n* Empty heading\n', 'a.md': page('A.', { title: 'A' }) }))
  assert.deepEqual(c.nav[0].items, [
    { title: 'A', path: 'a.md', items: [] },
    { title: 'Empty heading', items: [] }
  ])
})

test('catalog reads a git ref without checking it out', () => {
  const dir = book({ 'nav.md': '* [](a.md)\n', 'a.md': page('Committed.'), 'images/x.png': 'png' })
  const git = (...args) => execFileSync('git', ['-C', dir, ...args], { stdio: 'pipe' })
  git('init', '-q')
  git('add', '.')
  git('-c', 'user.name=t', '-c', 'user.email=t@example.com', 'commit', '-qm', 'book')
  fs.writeFileSync(path.join(dir, 'a.md'), page('Changed.'))
  fs.writeFileSync(path.join(dir, 'b.md'), page('New.'))
  const c = catalog(dir, { ref: 'HEAD' })
  assert.deepEqual([...c.pages.keys()], ['a.md'])
  assert.match(c.pages.get('a.md').text, /Committed\./)
  assert.equal(c.files.get('images/x.png').read().toString(), 'png')
  assert.deepEqual(c.nav[0].items, [{ title: 'A page', path: 'a.md', items: [] }])
  assert.match(catalog(dir).pages.get('a.md').text, /Changed\./)
})

test('catalog needs a book.yml', () => {
  const dir = book({})
  fs.rmSync(path.join(dir, 'book.yml'))
  assert.throws(() => catalog(dir), /no book\.yml/)
})

test('catalog reads a git ref of a book the working tree no longer has', () => {
  const repo = book({})
  const dir = path.join(repo, 'docs', 'book')
  const files = { 'book.yml': 'name: test\ntitle: Test book\n', 'nav.md': '* [](a.md)\n', 'a.md': page('A.'), '.drafts/b.md': page('B.') }
  for (const [p, text] of Object.entries(files)) {
    fs.mkdirSync(path.dirname(path.join(dir, p)), { recursive: true })
    fs.writeFileSync(path.join(dir, p), text)
  }
  const git = (...args) => execFileSync('git', ['-C', repo, ...args], { stdio: 'pipe' })
  git('init', '-q')
  git('add', '.')
  git('-c', 'user.name=t', '-c', 'user.email=t@example.com', 'commit', '-qm', 'book')
  // Both sources skip dot folders.
  assert.deepEqual([...catalog(dir).pages.keys()], ['a.md'])
  fs.rmSync(path.join(repo, 'docs'), { recursive: true })
  const c = catalog(dir, { ref: 'HEAD' })
  assert.deepEqual([...c.pages.keys()], ['a.md'])
  assert.deepEqual(c.messages, [])
})

test('catalog strips the trailing slash of book.yml folders', () => {
  const c = catalog(book({ 'book.yml': 'name: test\ntitle: Test book\ninternal_areas: [team/]\nexclude: [notes/]\n' }))
  assert.deepEqual([c.book.internal_areas, c.book.exclude], [['team'], ['notes']])
})

test('catalog reads book.yml\'s label, the prefix of its pages\' labels: none by default, and an error when it isn\'t one', () => {
  assert.equal(catalog(book({ 'book.yml': 'name: test\ntitle: Test book\nlabel: protophor/\n' })).book.label, 'protophor/')
  assert.equal(catalog(book({ 'book.yml': 'name: test\ntitle: Test book\nlabel: ""\n' })).book.label, '')
  for (const label of ['[x]', 'a b', '3', '[a/]', 'arch', '"arch*/"', 'a?/', 'a[b]/', '/', '"a\\\\b/"']) {
    const c = catalog(book({ 'book.yml': `name: test\ntitle: Test book\nlabel: ${label}\n` }))
    assert.equal(c.book.label, '', label)
    assert.deepEqual(c.messages.filter((m) => /label/.test(m.message)).map((m) => m.message), ["book.yml's label is not a prefix of labels, ending in / with no space, *, ?, [ or \\, such as arch/"], label)
  }
})
