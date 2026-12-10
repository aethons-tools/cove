// Builds the changes fixture (changes/: one component in current and goal,
// and an unmarked goal) with Antora and checks what extensions/changes.js
// publishes in goal: the Changes page, the change sites and the links between
// them, and the errors for unmarked differences. Hermetic: the content is read
// from this repo's working tree and the UI from test/ui. See standards/README.md.
'use strict'

const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { test } = require('node:test')
const generateSite = require('@antora/site-generator')

const here = path.join(__dirname, 'changes')
const repo = path.join(__dirname, '..', '..', '..')
const changes = path.join(__dirname, '..', 'changes.js')

// build builds current with goal (or the given goal dir) and returns the
// site's dir.
async function build ({ goal = 'goal', versions = ['current', goal], config = { versions: { goal: 'current' } } } = {}) {
  const out = fs.mkdtempSync(path.join(os.tmpdir(), 'book-changes-'))
  const playbook = {
    site: { title: 'Changes', start_page: 'book::index.adoc' },
    content: {
      sources: [{ url: repo, start_paths: versions.map((v) => path.relative(repo, path.join(here, v))), branches: ['HEAD'] }],
    },
    antora: { extensions: [{ require: changes, ...config }] },
    ui: { bundle: { url: path.join(__dirname, 'ui'), snapshot: true } },
    runtime: { fetch: false },
  }
  const file = path.join(out, 'antora-playbook.json')
  fs.writeFileSync(file, JSON.stringify(playbook))
  await generateSite(
    ['--playbook', file, '--to-dir', path.join(out, 'site'), '--cache-dir', path.join(out, '.cache'), '--quiet'],
    {}
  )
  return path.join(out, 'site')
}

function read (site, page) {
  return fs.readFileSync(path.join(site, 'book', page), 'utf8')
}

// sites returns a page's change sites: anchor, the change it links to, its
// count, and its previous and next links.
function sites (html) {
  return [...html.matchAll(/<div class="change-site" id="([^"]+)"><div class="change-nav">(.*?)<\/div>/g)].map(([, id, nav]) => ({
    id,
    change: nav.match(/class="change-name" href="([^"]+)"/)?.[1],
    count: nav.match(/class="change-count">([^<]+)</)?.[1],
    prev: nav.match(/class="change-prev" href="([^"]+)"/)?.[1] ?? null,
    next: nav.match(/class="change-next" href="([^"]+)"/)?.[1] ?? null,
  }))
}

test('marks each change site with its old text, anchor and links', async () => {
  const site = await build()
  const a = read(site, 'goal/a.html')
  assert.deepEqual(sites(a), [
    { id: 'change-cov-1-1', change: 'changes.html#cov-1', count: '1 of 2', prev: null, next: 'a.html#change-cov-1-2' },
    { id: 'change-cov-2-1', change: 'changes.html#cov-2', count: '1 of 2', prev: null, next: 'new.html#change-cov-2-1' },
    { id: 'change-cov-1-2', change: 'changes.html#cov-1', count: '2 of 2', prev: 'a.html#change-cov-1-1', next: null },
  ])
  assert.match(a, /<div class="change-old"><div class="change-label">Old<\/div><div class="paragraph">\s*<p>The old second paragraph\.<\/p>/)
  assert.match(a, /<div class="paragraph change-new">\s*<p>The new second paragraph\.<\/p>/)
  assert.match(a, /<div class="sect1 change-new">/)
  assert.match(a, /A paragraph goal removes\./, 'the removed paragraph is shown as old text')
  assert.doesNotMatch(a, /Kept first\.<\/p>\s*<\/div>\s*<\/div>\s*<div class="change-old"/)
  const added = read(site, 'goal/new.html')
  assert.deepEqual(sites(added), [
    { id: 'change-cov-2-1', change: 'changes.html#cov-2', count: '2 of 2', prev: 'a.html#change-cov-2-1', next: null },
  ])
  assert.match(added, /This page is new\./)
})

test('the Changes page lists each change site and tops the nav', async () => {
  const site = await build()
  const page = read(site, 'goal/changes.html')
  assert.match(page, /<h2 id="cov-1">.*?<\/h2>[\s\S]*?Rewords page A\.[\s\S]*?<li><a href="a\.html#change-cov-1-1">Page A<\/a> \(1\)<\/li><li><a href="a\.html#change-cov-1-2">Page A<\/a> \(2\)<\/li>/)
  assert.match(page, /<li><a href="a\.html#change-cov-2-1">Page A<\/a> \(1\)<\/li><li><a href="new\.html#change-cov-2-1">New page<\/a> \(2\)<\/li><li>Removed page: <code>gone\.adoc<\/code><\/li>/)
  const nav = read(site, 'goal/index.html')
  assert.ok(nav.indexOf('changes.html') < nav.indexOf('a.html'), 'Changes is first in the nav')
})

test('current is untouched', async () => {
  const site = await build()
  for (const page of ['index.html', 'a.html', 'gone.html']) assert.doesNotMatch(read(site, 'current/' + page), /change-/)
})

test('goal alone builds and hides the marks', async () => {
  const site = await build({ versions: ['goal'] })
  const a = read(site, 'goal/a.html')
  assert.doesNotMatch(a, /change-site|change-new/)
  assert.match(a, /The new second paragraph\./)
})

test('an unmarked difference fails the build', async () => {
  await assert.rejects(build({ goal: 'unmarked' }), (err) => {
    const m = err.message
    assert.match(m, /a\.adoc: changed text with no mark: "The new second paragraph\."/)
    assert.match(m, /a\.adoc: removed text with no mark: put change::<change>\[\] where it was \("A paragraph goal removes\."\)/)
    assert.match(m, /new\.adoc: a new page with no mark/)
    assert.match(m, /changes\.adoc: cov-1 has no change site/)
    return true
  })
})

test('unmarked: show shows unmarked differences instead of failing', async () => {
  const site = await build({ goal: 'unmarked', config: { versions: { goal: 'current' }, unmarked: 'show' } })
  const a = read(site, 'goal/a.html')
  assert.deepEqual(
    sites(a).map((s) => [s.id, s.change]),
    [
      ['change-unmarked-1', 'changes.html#unmarked'],
      ['change-unmarked-2', 'changes.html#unmarked'],
    ]
  )
  assert.match(a, /A paragraph goal removes\./)
  const page = read(site, 'goal/changes.html')
  assert.match(page, /<h2 id="unmarked">.*Not marked<\/h2>[\s\S]*<a href="a\.html#change-unmarked-1">Page A<\/a> \(1\)<\/li><li><a href="a\.html#change-unmarked-2">Page A<\/a> \(2\)<\/li><li><a href="new\.html#change-unmarked-1">New page<\/a> \(3\)/)
})

test('a config without versions fails', async () => {
  await assert.rejects(build({ config: {} }), /changes\.js needs `versions`/)
})
