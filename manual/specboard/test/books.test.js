import assert from 'node:assert/strict'
import { existsSync, mkdirSync, readdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import * as books from '../src/books.js'
import { Catalog } from '../src/catalog.js'
import { bookbuild } from '../src/render.js'
import * as requests from '../src/requests.js'
import { fixture, hash } from './fixture.js'

const ARCH = 'metafore/books/architecture'

// open opens COV-1 and returns its worktree and a Catalog of it.
async function open (t, { load } = {}) {
  const { root } = fixture(t)
  await requests.open(root, 'COV-1')
  const wt = requests.worktree(root, 'COV-1')
  const tmp = join(root, '.specboard/tmp/catalogs')
  const logs = []
  const catalog = () => new Catalog(wt, 'COV-1', { tmp, log: (m) => logs.push(m), ...(load && { load }) }).load()
  return { root, wt, tmp, logs, catalog }
}

const names = (book) => book.items.map((it) => it.heading ? `.${it.heading}` : `${'*'.repeat(it.depth)}${it.path}${it.flag ? ` ${it.flag}` : ''}`)

test('the tree: each book\'s nav.md files in order and depth, then pages no nav lists, with the request\'s flags', async (t) => {
  const { catalog } = await open(t)
  const [arch, help] = books.tree(await catalog())
  assert.equal(arch.book, 'architecture')
  assert.equal(arch.title, 'Architecture')
  assert.deepEqual(arch.areas, ['', 'usage'])
  assert.deepEqual(names(arch), [
    '*INDEX.md', '**manual.md changed', '***manual-diagrams.md', '.Decisions', '*decisions/0001.md',
    '.Usage', '*usage/serve.md',
    '.Not in nav', '*orphan.md',
  ])
  // Labels: the nav entry's text, else the page's title, else its file name.
  assert.deepEqual(arch.items.filter((it) => !it.heading).map((it) => it.label),
    ['Index', 'The manual', 'Diagrams', 'ADR 1', 'Serving', 'orphan'])
  assert.equal(arch.items[0].file, 'architecture/INDEX.md')
  assert.equal(arch.items.find((it) => it.path === 'usage/serve.md').area, 'usage')
  assert.deepEqual(arch.attachments, { '': ['proto.html'], usage: ['serve.html'] })
  assert.deepEqual([help.title, names(help)], ['Jam manual', ['*index.md']])
})

test('a page the request adds is in the tree with +, and a page it removes under Removed', async (t) => {
  const { wt, catalog } = await open(t)
  const dir = join(wt, 'metafore/requests/COV-1')
  mkdirSync(join(dir, 'architecture/usage'), { recursive: true })
  writeFileSync(join(dir, 'architecture/usage/new.md'), '---\n---\n# New\n')
  writeFileSync(join(dir, 'request.yml'), `title: One step
changelog: The manual counts its steps
removes:
  architecture/orphan.md: ${hash('No title here.')}
slots:
  1:
    anchored: ${hash('one')}
    text: two
`)
  const c = await catalog()
  assert.equal(c.left, null, JSON.stringify(c.left))
  const [arch] = books.tree(c)
  assert.deepEqual(names(arch), [
    '*INDEX.md', '**manual.md changed', '***manual-diagrams.md', '.Decisions', '*decisions/0001.md',
    '.Usage', '*usage/serve.md',
    '.Not in nav', '*usage/new.md new',
    '.Removed', '*orphan.md removed',
  ])
  assert.equal(arch.items.at(-1).removed, true)
  assert.ok(c.page('architecture/usage/new.md'))
  assert.equal(c.page('architecture/orphan.md'), null)
})

test('a page the request removes that a nav lists is under Removed only, not a heading too', async (t) => {
  const { wt, catalog } = await open(t)
  writeFileSync(join(wt, 'metafore/requests/COV-1/request.yml'), `title: One step
changelog: The manual counts its steps
removes:
  architecture/usage/serve.md: ${hash('---\n---\n# Serve `jam`\n')}
slots:
  1:
    anchored: ${hash('one')}
    text: two
`)
  const c = await catalog()
  assert.equal(c.left, null, JSON.stringify(c.left))
  const [arch] = books.tree(c)
  assert.deepEqual(names(arch), [
    '*INDEX.md', '**manual.md changed', '***manual-diagrams.md', '.Decisions', '*decisions/0001.md',
    '.Usage',
    '.Not in nav', '*orphan.md',
    '.Removed', '*usage/serve.md removed',
  ])
})

test('the catalog follows the worktree: a page added on disk, and a slot changed, show once it reads them again', async (t) => {
  const { wt, catalog, tmp } = await open(t)
  const c = await catalog()
  let changed = 0
  c.watch(() => changed++)
  const page = () => c.page('architecture/manual.md').catalog.pages.get('manual.md').text
  assert.match(page(), /:overlay\[two\]\{req=COV-1 slot=1\}/)
  const generation = c.generation
  writeFileSync(join(wt, ARCH, 'added.md'), '---\n---\n# Added\n')
  writeFileSync(join(wt, 'metafore/requests/COV-1/request.yml'), `title: One step
changelog: The manual counts its steps
slots:
  1:
    anchored: ${hash('one')}
    text: three
`)
  for (const end = Date.now() + 10_000; Date.now() < end && !/three/.test(page());) await new Promise((resolve) => setTimeout(resolve, 50))
  assert.ok(changed >= 1)
  assert.ok(c.generation > generation)
  assert.ok(c.page('architecture/added.md'))
  assert.match(page(), /:overlay\[three\]\{req=COV-1 slot=1\}/)
  // Each sync writes the books applied once, and the last sync's go.
  assert.equal(readdirSync(tmp).length, 2)
  c.close()
  await c.settled()
  await new Promise((resolve) => setTimeout(resolve, 50))
  assert.equal(existsSync(tmp) ? readdirSync(tmp).length : 0, 0)
})

test('a request overlay leaves out renders as-is, and says why', async (t) => {
  const { wt, catalog } = await open(t)
  writeFileSync(join(wt, 'metafore/requests/COV-1/request.yml'), 'title: One step\nchangelog: The manual counts its steps\nslots:\n  1:\n    bogus: 1\n')
  const c = await catalog()
  assert.equal(c.left.reason, 'errors')
  assert.deepEqual(c.changes, { changed: [], added: [], removed: [] })
  assert.doesNotMatch(c.page('architecture/manual.md').catalog.pages.get('manual.md').text, /:overlay/)
})

test('a book that does not load is in the tree with no pages and why, logged once', async (t) => {
  const { wt, catalog, logs } = await open(t)
  writeFileSync(join(wt, ARCH, 'book.yml'), 'name: architecture\nnav: [nav.md\n')
  const c = await catalog()
  const [arch, help] = books.tree(c)
  assert.deepEqual([arch.book, arch.items, arch.areas], ['architecture', [], []])
  assert.match(arch.error, /^architecture\/book\.yml: /)
  assert.equal(help.items.length, 1)
  await c.sync()
  assert.equal(logs.filter((m) => /architecture\/book\.yml/.test(m)).length, 1)
  assert.match(c.error('architecture/INDEX.md'), /book\.yml/)
})

test('a book.yml whose exclude or internal_areas is not a list is a book.yml error', async (t) => {
  for (const field of ['exclude', 'internal_areas']) {
    const { wt, catalog } = await open(t)
    writeFileSync(join(wt, ARCH, 'book.yml'), `name: architecture\ntitle: Architecture\nnav: [nav.md, usage/nav.md]\n${field}: superpowers\n`)
    const [arch] = books.tree(await catalog())
    assert.equal(arch.error, `architecture/book.yml: ${field}: a list of folders`)
  }
})

test('when applying the request throws, the books say why until a sync applies it', async (t) => {
  let fail = true
  const real = await bookbuild()
  const load = async () => ({ ...real, overlay: (...args) => { if (fail) throw new Error('boom'); return real.overlay(...args) } })
  const { catalog, logs } = await open(t, { load })
  const c = await catalog()
  assert.equal(c.state('architecture').error, 'applying COV-1: boom')
  assert.doesNotMatch(c.state('architecture').error, /restart/)
  assert.equal(logs.length, 1)
  fail = false
  await c.sync()
  assert.ok(c.state('architecture').catalog)
})

test('when the book build does not load, the books wait and say why', async (t) => {
  const { catalog, logs } = await open(t, { load: async () => { throw new Error('no unified') } })
  const c = await catalog()
  assert.match(c.state('architecture').error, /the book build did not load .*no unified/)
  assert.equal(logs.length, 1)
  assert.ok(await bookbuild())
})
