import assert from 'node:assert/strict'
import { execFileSync, spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { before, describe, test } from 'node:test'
import { checkHtml, site } from '../site.js'
import * as teamLayout from '../layouts/team.js'
import { book, FIXTURE, page } from './helpers.js'

const CLI = fileURLToPath(new URL('../cli.js', import.meta.url))

const outs = []
process.on('exit', () => {
  for (const dir of outs) fs.rmSync(dir, { recursive: true, force: true })
})
const tmp = () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bookbuild-site-'))
  outs.push(dir)
  return dir
}

// build writes a site of books, with a stub for Pagefind that records the
// folders it was run on, and returns the result, the folder, and a reader.
async function build (books, options = {}) {
  const out = tmp()
  const indexed = []
  const result = await site({ books, out, pagefind: async (dir) => { indexed.push(dir); return [] }, ...options })
  const read = (p) => fs.readFileSync(path.join(out, p), 'utf8')
  const has = (p) => fs.existsSync(path.join(out, p))
  return { ...result, out, indexed, read, has }
}
const errors = (r) => r.messages.filter((m) => m.level === 'error')
const lineOf = (text, s) => text.slice(0, text.indexOf(s)).split('\n').length
const only = (r, level) => r.messages.filter((m) => m.level === level).map(({ level, file, line, message }) => ({ level, file, line, message }))

// repo is a git repository with the fixture book in book/ on three branches:
// release; main, which adds a page and the book other/; and goal, which adds
// the Changes page.
function repo () {
  const dir = tmp()
  const git = (...args) => execFileSync('git', ['-C', dir, ...args], { stdio: 'pipe' })
  const commit = (message) => {
    git('add', '-A')
    git('-c', 'user.name=t', '-c', 'user.email=t@example.com', 'commit', '-qm', message)
  }
  git('init', '-q', '-b', 'release')
  fs.cpSync(FIXTURE, path.join(dir, 'book'), { recursive: true })
  commit('release')
  git('checkout', '-q', '-b', 'main')
  fs.writeFileSync(path.join(dir, 'book/new.md'), page('Only on Next.', { title: 'A new page' }))
  fs.appendFileSync(path.join(dir, 'book/nav.md'), '* [](new.md)\n')
  fs.mkdirSync(path.join(dir, 'other'))
  fs.writeFileSync(path.join(dir, 'other/book.yml'), 'name: other\ntitle: Other book\n')
  fs.writeFileSync(path.join(dir, 'other/nav.md'), '* [](start.md)\n')
  fs.writeFileSync(path.join(dir, 'other/start.md'), page('The other book.', { title: 'Other start' }))
  commit('main')
  git('checkout', '-q', '-b', 'goal')
  fs.writeFileSync(path.join(dir, 'book/changes.md'), page('## COV-1: A change\n\nWhat it changes.', { title: 'Changes' }))
  commit('goal')
  return dir
}

describe('the fixture book on three branches', () => {
  let dir
  let books
  let team
  let customer
  before(async () => {
    dir = repo()
    books = [
      { dir: path.join(dir, 'book'), branches: [{ ref: 'release', version: 'released' }, { ref: 'main', version: 'next' }, { ref: 'goal', version: 'goal' }] },
      { dir: path.join(dir, 'other'), branches: [{ ref: 'release', version: 'released' }, { ref: 'main', version: 'next' }] }
    ]
    team = await build(books, { build: 'team' })
    customer = await build(books, { build: 'customer', title: 'Jam manual', back: { text: 'Back to Jam', href: '/app/' } })
  })

  test('both builds have no errors, and warn of the book a branch is missing', () => {
    for (const r of [team, customer]) {
      assert.deepEqual(errors(r), [])
      assert.deepEqual(r.messages.filter((m) => m.level === 'warning').map((m) => [m.file, m.version, m.message]), [
        [path.join(dir, 'other'), 'released', `skipped: ${path.join(dir, 'other')} at release: no book.yml`]
      ])
    }
  })

  test('the team build writes each version into <book>/<version>/, team-only pages included', () => {
    for (const v of ['released', 'next', 'goal']) {
      for (const p of ['index.html', 'guide.html', 'secret.html', 'conventions/index.html', 'team/runbook.html', 'images/pic.png', 'attachments/mock.html']) {
        assert.ok(team.has(`fixture/${v}/${p}`), `fixture/${v}/${p}`)
      }
    }
    assert.ok(team.has('fixture/next/new.html'))
    assert.ok(!team.has('fixture/released/new.html'))
    assert.ok(team.has('fixture/goal/changes.html'))
    assert.ok(team.has('other/next/start.html'))
    assert.ok(!team.has('other/released'))
    assert.ok(!team.has('fixture/released/notes'), 'an excluded folder is not published')
    assert.deepEqual(fs.readFileSync(path.join(team.out, 'fixture/released/images/pic.png')), fs.readFileSync(path.join(FIXTURE, 'images/pic.png')))
    assert.ok(team.has('_/book.css') && team.has('_/book.js'))
  })

  test('the site opens on Released; each book and version has a start page; every site has a 404.html', () => {
    for (const r of [team, customer]) {
      assert.match(r.read('index.html'), /<meta http-equiv="refresh" content="0; url=fixture\/released\/index\.html">/)
      assert.match(r.read('fixture/index.html'), /url=released\/index\.html"/)
      assert.match(r.read('other/index.html'), /url=next\/start\.html"/, 'a book with no Released opens on its first version')
      assert.match(r.read('other/next/index.html'), /url=start\.html"/)
      assert.match(r.read('404.html'), /<link rel="stylesheet" href="\/_\/book\.css">/)
      assert.match(r.read('404.html'), /Page not found/)
    }
  })

  test('the team layout has the book panel, the version switcher, the banners, and search', () => {
    const guide = team.read('fixture/released/guide.html')
    assert.match(guide, /<title>The guide · Fixture book · Released<\/title>/)
    assert.match(guide, /<link rel="stylesheet" href="\.\.\/\.\.\/_\/book\.css">/)
    assert.match(guide, /<script src="\.\.\/\.\.\/_\/book\.js"><\/script>/)
    assert.match(guide, /<nav class="versions" aria-label="Version"><a href="\.\.\/\.\.\/fixture\/released\/guide\.html" class="on">Released<\/a><a href="\.\.\/\.\.\/fixture\/next\/guide\.html">Next<\/a><a href="\.\.\/\.\.\/fixture\/goal\/guide\.html">Goal<\/a><\/nav>/)
    assert.match(guide, /<li><span class="on">Fixture book<\/span> <a href="\.\.\/\.\.\/fixture\/released\/index\.html" class="on">Released<\/a>.*<\/li><li><span>Other book<\/span> <a href="\.\.\/\.\.\/other\/next\/start\.html">Next<\/a><\/li>/)
    assert.match(guide, /<input id="search-input"/)
    assert.match(guide, /<input id="search-book" type="checkbox"> In this book/)
    assert.match(guide, /<body data-root="\.\.\/\.\.\/" data-book="fixture">/)
    assert.match(guide, /<article class="doc" data-pagefind-body data-pagefind-filter="book:fixture"/)
    assert.doesNotMatch(guide, /class="banner"/)
    assert.match(team.read('fixture/next/guide.html'), /<p class="banner">Merged, not released yet\.<\/p>/)
    assert.match(team.read('fixture/goal/guide.html'), /<p class="banner">How it should work, not necessarily how it works today\.<\/p>/)
    // A page a version doesn't have: the switcher goes to that version's start page.
    assert.match(team.read('fixture/next/new.html'), /<a href="\.\.\/\.\.\/fixture\/released\/index\.html" class="missing" title="Not in this version: its start page">Released<\/a>/)
    // A page in a folder links up to the site's root.
    assert.match(team.read('fixture/released/conventions/index.html'), /href="\.\.\/\.\.\/\.\.\/_\/book\.css"/)
    assert.match(team.read('fixture/released/conventions/index.html'), /<a href="\.\.\/guide\.html">The guide<\/a>/)
  })

  test('the team build marks team-only pages and areas in the nav, and puts the Changes page at its top on Goal', () => {
    const guide = team.read('fixture/goal/guide.html')
    assert.match(guide, /<nav class="side" aria-label="Fixture book"><ul><li><a href="changes\.html">Changes<\/a><\/li><\/ul><ul><li><a href="index\.html">Fixture book<\/a><\/li>/)
    assert.match(guide, /<a href="secret\.html">The secret page<\/a> <span class="team-only">Team only<\/span>/)
    assert.match(guide, /<a href="team\/runbook\.html">The runbook<\/a> <span class="team-only">Team only<\/span>/)
    assert.match(guide, /<a href="guide\.html" class="on" aria-current="page">The guide<\/a>/)
    assert.match(guide, /<div class="internal"><p>Only the team reads this\.<\/p><\/div>/)
    assert.doesNotMatch(team.read('fixture/next/guide.html'), /changes\.html/)
  })

  test('the customer build drops team-only pages, areas, nav entries and the Changes page', () => {
    for (const v of ['released', 'next', 'goal']) {
      assert.ok(customer.has(`fixture/${v}/guide.html`))
      assert.ok(!customer.has(`fixture/${v}/secret.html`), `${v}/secret.html`)
      assert.ok(!customer.has(`fixture/${v}/team`), `${v}/team/`)
    }
    assert.ok(!customer.has('fixture/goal/changes.html'))
    const guide = customer.read('fixture/goal/guide.html')
    assert.match(guide, /<nav class="side" aria-label="Fixture book"><ul><li><a href="index\.html">Fixture book<\/a><\/li><li class="has-items"><span class="nav-head">Guides<\/span><ul><li><a href="guide\.html" class="on" aria-current="page">The guide<\/a><\/li><\/ul><\/li><li><a href="conventions\/index\.html">Conventions<\/a><\/li><li><a href="new\.html">A new page<\/a><\/li><\/ul><\/nav>/)
    for (const p of ['fixture/released/index.html', 'fixture/released/guide.html']) {
      assert.doesNotMatch(customer.read(p), /internal|team-only|Team only|Only the team|secret|runbook|changes/i, p)
    }
  })

  test('the customer layout has the page, the nav and the link back, and no search or versions', () => {
    const guide = customer.read('fixture/released/guide.html')
    assert.match(guide, /<title>The guide · Fixture book<\/title>/)
    assert.match(guide, /<a class="brand" href="index\.html">Jam manual<\/a>/)
    assert.match(guide, /<a href="\/app\/">Back to Jam<\/a>/)
    assert.match(guide, /<script src="\.\.\/\.\.\/_\/book\.js"><\/script>/)
    assert.doesNotMatch(guide, /search|versions|pagefind|banner/)
  })

  test('catalog.json lists each book, its versions, and each published page', () => {
    const cat = JSON.parse(team.read('catalog.json'))
    assert.deepEqual(cat.books, [
      {
        name: 'fixture',
        title: 'Fixture book',
        versions: [{ name: 'released', prerelease: false }, { name: 'next', prerelease: true }, { name: 'goal', prerelease: true }]
      },
      { name: 'other', title: 'Other book', versions: [{ name: 'next', prerelease: true }] }
    ])
    const pages = (version) => cat.pages.filter((p) => p.book === 'fixture' && p.version === version).map((p) => p.path)
    assert.deepEqual(pages('released'), ['conventions/index.md', 'guide.md', 'index.md', 'secret.md', 'team/runbook.md'])
    assert.deepEqual(pages('goal'), ['changes.md', 'conventions/index.md', 'guide.md', 'index.md', 'new.md', 'secret.md', 'team/runbook.md'])
    assert.deepEqual(cat.pages.find((p) => p.version === 'next' && p.path === 'conventions/index.md'),
      { book: 'fixture', version: 'next', path: 'conventions/index.md', label: 'conventions/index', title: 'Conventions', url: '/fixture/next/conventions/index.html' })
    assert.deepEqual(Object.keys(cat), ['books', 'pages'])
    for (const p of cat.pages) assert.deepEqual(Object.keys(p), ['book', 'version', 'path', 'label', 'title', 'url'])

    const published = JSON.parse(customer.read('catalog.json')).pages.filter((p) => p.version === 'goal').map((p) => p.path)
    assert.deepEqual(published, ['conventions/index.md', 'guide.md', 'index.md', 'new.md'])
  })

  test('Pagefind runs on the team site only, after it is written', () => {
    assert.deepEqual(team.indexed, [team.out])
    assert.deepEqual(customer.indexed, [])
  })

  test('a book built from the working tree', async () => {
    const r = await build([{ dir: FIXTURE, branches: [{ version: 'released' }] }], { build: 'customer' })
    assert.deepEqual(r.messages, [])
    assert.ok(r.has('fixture/released/index.html'))
    // With no title, the site's is the book's; with no back, no link back.
    const guide = r.read('fixture/released/guide.html')
    assert.match(guide, /<a class="brand" href="index\.html">Fixture book<\/a>\n<button class="theme"/)
    assert.doesNotMatch(guide, /class="back"/)
  })
})

test('a missing book or branch is skipped with a warning; a book that can\'t be read is an error', async () => {
  const dir = repo()
  const good = { dir: path.join(dir, 'book'), branches: [{ ref: 'main', version: 'next' }, { ref: 'gone', version: 'goal' }] }
  const missing = { dir: path.join(dir, 'nowhere'), branches: [{ version: 'next' }] }
  const bad = { dir: book({ 'book.yml': 'name: [unclosed\n', 'nav.md': '' }), branches: [{ version: 'next' }] }
  const notGit = { dir: book({ 'nav.md': '' }), branches: [{ ref: 'main', version: 'next' }] }
  const r = await build([good, missing, bad, notGit])
  assert.deepEqual(r.messages.filter((m) => /^skipped/.test(m.message)).map((m) => [m.level, m.file, m.message.split(':')[0]]), [
    ['warning', good.dir, 'skipped'],
    ['warning', missing.dir, 'skipped'],
    ['error', bad.dir, 'skipped'],
    ['error', notGit.dir, 'skipped']
  ])
  assert.ok(r.has('fixture/next/index.html'))
})

describe('cli.js', () => {
  const cli = (...args) => spawnSync(process.execPath, [CLI, ...args], { encoding: 'utf8' })

  test('--branch of the branch checked out is its commit when --tree builds the working tree', () => {
    const dir = repo()
    fs.appendFileSync(path.join(dir, 'book/guide.md'), '\nNot yet committed.\n')
    const out = tmp()
    const r = cli('--out', out, '--root', dir, '--branch', 'goal=next', '--tree', 'local', 'book')
    assert.equal(r.status, 0, r.stdout + r.stderr)
    assert.doesNotMatch(fs.readFileSync(path.join(out, 'fixture/next/guide.html'), 'utf8'), /Not yet committed/)
    assert.match(fs.readFileSync(path.join(out, 'fixture/local/guide.html'), 'utf8'), /Not yet committed/)
    // Without --tree, it is the working tree.
    const alone = tmp()
    assert.equal(cli('--out', alone, '--root', dir, '--branch', 'goal=next', 'book').status, 0)
    assert.match(fs.readFileSync(path.join(alone, 'fixture/next/guide.html'), 'utf8'), /Not yet committed/)
  })

  test('protophor.yml gives the team site\'s title, the repository\'s name without one', () => {
    const dir = repo()
    const brand = (out) => fs.readFileSync(path.join(out, 'fixture/next/guide.html'), 'utf8').match(/<a class="brand"[^>]*>([^<]*)</)[1]
    const out = tmp()
    assert.equal(cli('--out', out, '--root', dir, '--tree', 'next', 'book').status, 0)
    assert.equal(brand(out), path.basename(dir))
    fs.writeFileSync(path.join(dir, 'protophor.yml'), 'site: {title: Our books}\n')
    const titled = tmp()
    assert.equal(cli('--out', titled, '--root', dir, '--tree', 'next', 'book').status, 0)
    assert.equal(brand(titled), 'Our books')
    fs.writeFileSync(path.join(dir, 'protophor.yml'), 'site: {titel: Our books}\n')
    const bad = cli('--out', tmp(), '--root', dir, '--tree', 'next', 'book')
    assert.equal(bad.status, 2)
    assert.match(bad.stderr, /protophor\.yml: site: unknown key titel/)
  })

  test('--customer builds protophor.yml\'s site.customer, with its base and link back, and fails without one', () => {
    const dir = repo()
    const none = cli('--out', tmp(), '--root', dir, '--customer', '--tree', 'released', 'book')
    assert.equal(none.status, 2)
    assert.match(none.stderr, /protophor\.yml has no site\.customer/)
    fs.mkdirSync(path.join(dir, 'metafore/books'), { recursive: true })
    fs.renameSync(path.join(dir, 'book'), path.join(dir, 'metafore/books/help'))
    fs.writeFileSync(path.join(dir, 'protophor.yml'), 'site:\n  title: Our books\n  customer: {book: help, base: /app/manual/, back: {text: Back to the app, href: /app/}}\n')
    const out = tmp()
    const r = cli('--out', out, '--root', dir, '--customer', '--tree', 'released')
    assert.equal(r.status, 0, r.stdout + r.stderr)
    assert.match(r.stdout, /wrote the customer site of metafore\/books\/help \(released\)/)
    const guide = fs.readFileSync(path.join(out, 'fixture/released/guide.html'), 'utf8')
    assert.match(guide, /<a class="brand" href="index\.html">Fixture book<\/a>/)
    assert.match(guide, /<nav class="back" aria-label="Back to the app"><a href="\/app\/">Back to the app<\/a><\/nav>/)
    assert.match(fs.readFileSync(path.join(out, '404.html'), 'utf8'), /href="\/app\/manual\/"/)
    // --base overrides site.customer.base.
    const based = tmp()
    assert.equal(cli('--out', based, '--root', dir, '--customer', '--base', '/m/', '--tree', 'released').status, 0)
    assert.match(fs.readFileSync(path.join(based, '404.html'), 'utf8'), /href="\/m\/"/)
  })

  test('--unmarked takes show or error, not an empty value', () => {
    const r = cli('--out', tmp(), '--unmarked', '', '--tree', 'next', 'book')
    assert.equal(r.status, 2)
    assert.match(r.stderr, /--unmarked : show or error/)
  })
})

test('Pagefind indexes the team site into pagefind/', async () => {
  const out = tmp()
  const r = await site({ books: [{ dir: FIXTURE, branches: [{ version: 'released' }] }], out })
  assert.deepEqual(r.messages, [])
  assert.ok(fs.existsSync(path.join(out, 'pagefind/pagefind.js')))
  assert.ok(fs.readdirSync(path.join(out, 'pagefind/index')).length > 0)
})

describe('team-only content', () => {
  const branches = [{ version: 'released' }]

  test('the customer build drops a nav heading whose entries are all dropped', async () => {
    const dir = book({
      'nav.md': '* [](a.md)\n* Team\n  * [](b.md)\n* Empty heading\n',
      'a.md': page('A.'),
      'b.md': page('B.', { front: 'internal: true\n', title: 'B' })
    })
    const nav = (r) => r.read('test/released/a.html').match(/<nav class="side".*<\/nav>/)[0]
    const customer = await build([{ dir, branches }], { build: 'customer' })
    assert.equal(nav(customer), '<nav class="side" aria-label="Test book"><ul><li><a href="a.html" class="on" aria-current="page">A page</a></li><li><span class="nav-head">Empty heading</span></li></ul></nav>')
    const team = await build([{ dir, branches }], { build: 'team' })
    assert.match(nav(team), /<span class="nav-head">Team<\/span><ul><li><a href="b\.html">B<\/a> <span class="team-only">Team only<\/span><\/li><\/ul>/)
  })

  test('a file no published page uses is not published, nor one used only from team-only content in the customer build', async () => {
    const dir = book({
      'nav.md': '* [](a.md)\n',
      'a.md': page(':::internal\n![Team](images/team.png)\n:::\n\n![Both](images/both.png)'),
      'images/team.png': 'team',
      'images/both.png': 'both',
      'images/unused.png': 'unused'
    })
    const team = await build([{ dir, branches }], { build: 'team' })
    const customer = await build([{ dir, branches }], { build: 'customer' })
    assert.deepEqual([team.has('test/released/images/team.png'), team.has('test/released/images/both.png'), team.has('test/released/images/unused.png')], [true, true, false])
    assert.deepEqual([customer.has('test/released/images/team.png'), customer.has('test/released/images/both.png'), customer.has('test/released/images/unused.png')], [false, true, false])
  })
})

describe('the customer build\'s leak checks', () => {
  const branches = [{ version: 'released' }]

  test('a kept page that links to a team-only page or area', async () => {
    const dir = book({
      'book.yml': 'name: test\ntitle: Test book\nnav: [nav.md, team/nav.md]\ninternal_areas: [team]\n',
      'nav.md': '* [](a.md)\n* [](b.md)\n',
      'team/nav.md': '* [](c.md)\n',
      'a.md': page('See [b](b.md).\n\nAnd [c](team/c.md).'),
      'b.md': page('B.', { front: 'internal: true\n' }),
      'team/c.md': page('C.')
    })
    const r = await build([{ dir, branches }], { build: 'customer' })
    assert.deepEqual(only(r, 'error'), [
      { level: 'error', file: 'a.md', line: 5, message: 'link to a team-only page: b.md' },
      { level: 'error', file: 'a.md', line: 7, message: 'link to a team-only page: team/c.md' }
    ])
    assert.equal((await build([{ dir, branches }], { build: 'team' })).errors, 0)
  })

  test('a kept page that links to a section the build dropped', async () => {
    const dir = book({
      'nav.md': '* [](a.md)\n* [](b.md)\n',
      'a.md': page('See [it](b.md#team-notes).'),
      'b.md': page(':::internal\n## Team notes\n:::')
    })
    const r = await build([{ dir, branches }], { build: 'customer' })
    assert.deepEqual(only(r, 'error'), [
      { level: 'error', file: 'a.md', line: 5, message: "link to a section that isn't there: b.md#team-notes" }
    ])
  })

  test('a kept page that links to the Changes page', async () => {
    const dir = book({
      'nav.md': '* [](a.md)\n',
      'a.md': page('See [the changes](changes.md).\n\n:::internal\nAnd [here](changes.md).\n:::'),
      'changes.md': page('## COV-1: A change', { title: 'Changes' })
    })
    const r = await build([{ dir, branches }], { build: 'customer' })
    assert.deepEqual(only(r, 'error'), [
      { level: 'error', file: 'a.md', line: 5, message: 'link to the Changes page, which the customer build leaves out: changes.md' }
    ])
  })

  test('a book whose start page is team-only', async () => {
    for (const [start, line, files] of [
      ['a.md', 3, { 'a.md': page('A.', { front: 'updated: x\ninternal: true\n' }) }],
      ['team/a.md', 1, { 'book.yml': 'name: test\ntitle: Test book\ninternal_areas: [team]\n', 'nav.md': '* [](team/a.md)\n* [](b.md)\n', 'team/a.md': page('A.') }]
    ]) {
      const dir = book({ 'nav.md': '* [](a.md)\n* [](b.md)\n', 'b.md': page('B.'), ...files })
      const r = await build([{ dir, branches }], { build: 'customer' })
      assert.deepEqual(only(r, 'error'), [{ level: 'error', file: start, line, message: 'the book\'s start page is team-only' }])
      assert.match(r.read('test/released/index.html'), /url=b\.html"/, 'the site opens on the first page it publishes')
      assert.equal((await build([{ dir, branches }], { build: 'team' })).errors, 0)
    }
  })

  test('any published element with the class internal', async () => {
    const leaky = { ...teamLayout, page: (ctx) => teamLayout.page(ctx).replace('<main class="main">', '<main class="main">\n<p class="note internal">Leak</p>') }
    const dir = book({ 'nav.md': '* [](a.md)\n', 'a.md': page('A.') })
    const r = await build([{ dir, branches }], { build: 'customer', layouts: { customer: leaky } })
    assert.deepEqual(only(r, 'error'), [
      { level: 'error', file: 'test/released/a.html', line: lineOf(r.read('test/released/a.html'), '<p class="note internal">'), message: 'team-only content published: <p class="note internal">' }
    ])
    const team = await build([{ dir, branches }], { build: 'team', layouts: { team: leaky } })
    assert.equal(team.errors, 0)
  })
})

describe('no inline script or style', () => {
  test('both builds write pages with none, and fail on any', async () => {
    const dir = book({ 'nav.md': '* [](a.md)\n', 'a.md': page('A.') })
    const inline = {
      ...teamLayout,
      page: (ctx) => teamLayout.page(ctx).replace('</article>', '</article>\n<script>alert(1)</script>\n<style>p{}</style>\n<p style="color:red" onclick="go()">x</p>'),
      notFound: () => '<!doctype html><body ONLOAD="x()"></body>'
    }
    for (const b of ['team', 'customer']) {
      assert.equal((await build([{ dir, branches: [{ version: 'released' }] }], { build: b })).errors, 0)
      const r = await build([{ dir, branches: [{ version: 'released' }] }], { build: b, layouts: { [b]: inline } })
      const at = (s) => lineOf(r.read('test/released/a.html'), s)
      assert.deepEqual(only(r, 'error'), [
        { level: 'error', file: 'test/released/a.html', line: at('<script>alert'), message: 'an inline <script>: load scripts as files' },
        { level: 'error', file: 'test/released/a.html', line: at('<style>'), message: 'a <style> element: styles go in book.css' },
        { level: 'error', file: 'test/released/a.html', line: at('<p style'), message: 'a style attribute on <p>: styles go in book.css' },
        { level: 'error', file: 'test/released/a.html', line: at('<p style'), message: 'an event-handler attribute, onclick, on <p>: scripts go in book.js' },
        { level: 'error', file: '404.html', line: 1, message: 'an event-handler attribute, onload, on <body>: scripts go in book.js' }
      ])
    }
  })

  test('checkHtml allows a script file, and reads past comments and text', () => {
    assert.deepEqual(checkHtml('<script src="a.js"></script>\n<!-- <script>x</script> -->\n<p>&lt;style&gt; one="two"</p>\n<a href="x" data-on="y">'), [])
    assert.deepEqual(checkHtml('<p class="internal">', { customer: false }), [])
    assert.deepEqual(checkHtml('\n<span class="a internal">', { customer: true }), [
      { level: 'error', line: 2, message: 'team-only content published: <span class="a internal">' }
    ])
    assert.deepEqual(checkHtml('<a href=" JavaScript:x()">x</a>'), [
      { level: 'error', line: 1, message: 'a javascript: URL in href on <a>: scripts go in book.js' }
    ])
    assert.deepEqual(checkHtml('<img src="x.png"\n  onerror=\'x()\'>'), [
      { level: 'error', line: 1, message: 'an event-handler attribute, onerror, on <img>: scripts go in book.js' }
    ])
  })
})
