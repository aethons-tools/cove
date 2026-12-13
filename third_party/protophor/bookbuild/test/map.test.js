import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { describe, test } from 'node:test'
import { book, page } from './helpers.js'
import { pageLabel, readMap } from '../metafore/map.js'
import { check } from '../requests/check.js'
import { site } from '../site.js'

const outs = []
process.on('exit', () => {
  for (const dir of outs) fs.rmSync(dir, { recursive: true, force: true })
})
const tmp = () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bookbuild-map-'))
  outs.push(dir)
  return dir
}

const MAP = `title: Jam
districts:
  - id: intercom
    name: Intercom & sessions
    at: [0, 0]
    size: [4, 3]
    height: 1.2
    pages: [arch/usage/jam/*, ROOT/concepts/*]
  - id: process
    name: Process (jam-config)
    outside: true
    teams: [AET]
    at: [-4.6, 7]
    size: [3.4, 4]
links:
  - [process, intercom]
`

// repo returns a repository with an architecture book (labelled arch/), the
// help book (named jam), a request, and files on top.
const repo = (files = {}) => book({
  'metafore/books/architecture/book.yml': 'name: architecture\ntitle: Architecture\nlabel: arch/\n',
  'metafore/books/architecture/nav.md': '- [Projects](usage/jam/projects.md)\n',
  'metafore/books/architecture/usage/jam/projects.md': page('Projects.', { title: 'Projects' }),
  'metafore/books/help/book.yml': 'name: jam\ntitle: Jam manual\n',
  'metafore/books/help/nav.md': '- [Spec board](concepts/spec-board.md)\n- [Agent context](projects/agent-context.md)\n',
  'metafore/books/help/concepts/spec-board.md': page('Boards.', { front: 'id: ROOT/concepts/spec-board\n', title: 'Spec board' }),
  'metafore/books/help/projects/agent-context.md': page('Context.', { title: 'Agent context' }),
  'metafore/requests/COV-1/request.yml': 'title: T\nchangelog: C\nslots:\n  1:\n    text: twice\n',
  'metafore/map.yml': MAP,
  ...files
})

// build writes repo's site, with its books' working trees as Next, and
// returns {out, result}.
async function build (root, options = {}) {
  const out = tmp()
  const books = ['architecture', 'help'].map((b) => ({ dir: path.join(root, 'metafore/books', b), branches: [{ version: 'next' }] }))
  const result = await site({ books, out, root, pagefind: async () => [], ...options })
  return { out, result }
}
const read = (out, f) => JSON.parse(fs.readFileSync(path.join(out, f), 'utf8'))

describe('readMap', () => {
  test('returns the districts with their defaults', () => {
    const { map, problems } = readMap(repo({ 'metafore/map.yml': 'title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 2]}\n' }))
    assert.deepEqual(problems, [])
    assert.deepEqual(map, {
      title: 'T',
      districts: [{ id: 'a', name: 'A', at: [0, 0], size: [1, 2], height: 1, outside: false, teams: [], pages: [] }],
      links: []
    })
  })

  test('keeps what the map sets', () => {
    const { map, problems } = readMap(repo())
    assert.deepEqual(problems, [])
    assert.deepEqual(map.districts[1], { id: 'process', name: 'Process (jam-config)', at: [-4.6, 7], size: [3.4, 4], height: 1, outside: true, teams: ['AET'], pages: [] })
    assert.deepEqual(map.links, [['process', 'intercom']])
  })

  test('a duplicate district id is an error, at its line', () => {
    const { problems } = readMap(repo({ 'metafore/map.yml': 'title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1]}\n  - {id: a, name: B, at: [2, 0], size: [1, 1]}\n' }))
    assert.deepEqual(problems.map((p) => [p.level, p.code, p.line]), [['error', 'bad-map', 4]])
    assert.match(problems[0].message, /two districts with id a/)
  })

  test('a link to an unknown district is an error', () => {
    const { problems } = readMap(repo({ 'metafore/map.yml': 'title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1]}\nlinks:\n  - [a, nowhere]\n' }))
    assert.deepEqual(problems.map((p) => [p.level, p.code, p.line]), [['error', 'bad-map', 5]])
    assert.match(problems[0].message, /nowhere/)
  })

  test('a district with no id, name, at or size is an error', () => {
    const { problems } = readMap(repo({ 'metafore/map.yml': 'title: T\ndistricts:\n  - {id: a, at: [0], size: [1, 1], pages: x}\n' }))
    assert.deepEqual(problems.map((p) => p.message), [
      'district a has no name',
      'district a\'s at is not two numbers',
      'district a\'s pages is not a list of strings'
    ])
  })

  test('a page glob path.Match rejects, or that runs backwards, is an error', () => {
    const yml = 'title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1], pages: [arch/x, "arch/[z-a]", "arch/[", "a\\\\", "[]]"]}\n'
    const { map, problems } = readMap(repo({ 'metafore/map.yml': yml }))
    assert.equal(map, null)
    assert.deepEqual(problems.map((p) => [p.code, p.line, p.message]), [
      ['bad-map', 3, 'district a\'s page glob arch/[z-a]: the range z-a runs backwards'],
      ['bad-map', 3, 'district a\'s page glob arch/[: a [ has no ]'],
      ['bad-map', 3, 'district a\'s page glob a\\: it ends in \\'],
      ['bad-map', 3, 'district a\'s page glob []]: a class has a bad character']
    ])
  })

  test('districts or links as an alias is an error, not a crash', () => {
    const d = '  - &d {id: a, name: A, at: [0, 0], size: [1, 1]}\n'
    for (const yml of [`title: T\nx: &l\n${d}districts: *l\n`, `title: T\ndistricts:\n${d}l: &l [[a, a]]\nlinks: *l\n`]) {
      const { map, problems } = readMap(repo({ 'metafore/map.yml': yml }))
      assert.equal(map, null)
      assert.deepEqual(problems.map((p) => p.code), ['bad-map'])
    }
  })

  test('YAML it can\'t read is an error', () => {
    const { map, problems } = readMap(repo({ 'metafore/map.yml': 'districts: [\n' }))
    assert.equal(map, null)
    assert.deepEqual(problems.map((p) => [p.level, p.code]), [['error', 'bad-map']])
  })

  test('no map.yml: no map and no problem', () => {
    const root = repo()
    fs.rmSync(path.join(root, 'metafore/map.yml'))
    assert.deepEqual(readMap(root), { map: null, problems: [], lines: [] })
  })
})

test('pageLabel: the book\'s label, then the page\'s id', () => {
  assert.equal(pageLabel('arch/', 'usage/jam/projects'), 'arch/usage/jam/projects')
  assert.equal(pageLabel('', 'ROOT/concepts/spec-board'), 'ROOT/concepts/spec-board')
})

describe('check: the map', () => {
  const codes = (root) => check(root).filter((f) => f.code.startsWith('map-') || f.code === 'bad-map').map((f) => [f.level, f.code, f.file, f.message])

  test('a district that covers no page, and a page no district covers, are info', () => {
    assert.deepEqual(codes(repo()), [
      ['info', 'map-uncovered-page', 'metafore/books/help/projects/agent-context.md', 'no district covers projects/agent-context'],
      ['info', 'map-empty-district', 'metafore/map.yml', 'district process covers no page']
    ])
  })

  test('a glob\'s * doesn\'t cross a /', () => {
    const root = repo({ 'metafore/map.yml': 'title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1], pages: [arch/*, ROOT/*, projects/*]}\n' })
    assert.deepEqual(codes(root).map((c) => c[3]), ['no district covers arch/usage/jam/projects', 'no district covers ROOT/concepts/spec-board'])
  })

  test('a page\'s label is its book\'s label and its id, whatever the book is named', () => {
    // Without a label, the architecture book's pages are their ids; with
    // one, any book's pages take it.
    const root = repo({
      'metafore/books/architecture/book.yml': 'name: architecture\ntitle: Architecture\n',
      'metafore/books/help/book.yml': 'name: jam\ntitle: Jam manual\nlabel: help/\n',
      'metafore/map.yml': 'title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1], pages: [usage/jam/*, help/ROOT/concepts/*]}\n'
    })
    assert.deepEqual(codes(root).map((c) => c[3]), ['no district covers help/projects/agent-context'])
  })

  test('a book.yml label that isn\'t one fails the check, at its book.yml, beside the findings on the labels it leaves', () => {
    const root = repo({ 'metafore/books/architecture/book.yml': 'name: architecture\ntitle: Architecture\nlabel: arch\n' })
    const found = check(root).filter((f) => f.code === 'bad-label' || f.code === 'map-uncovered-page').map((f) => [f.level, f.code, f.file])
    assert.deepEqual(found, [
      ['error', 'bad-label', 'metafore/books/architecture/book.yml'],
      ['info', 'map-uncovered-page', 'metafore/books/architecture/usage/jam/projects.md'],
      ['info', 'map-uncovered-page', 'metafore/books/help/projects/agent-context.md']
    ])
  })

  test('a map error fails the check', () => {
    const root = repo({ 'metafore/map.yml': 'title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1]}\nlinks: [[a, b]]\n' })
    assert.deepEqual(codes(root).filter((c) => c[0] === 'error').map((c) => c.slice(0, 3)), [['error', 'bad-map', 'metafore/map.yml']])
  })

  test('no map.yml: no map findings', () => {
    const root = repo()
    fs.rmSync(path.join(root, 'metafore/map.yml'))
    assert.deepEqual(codes(root), [])
  })
})

describe('site: map.json, requests.json and labels', () => {
  test('the team site writes map.json and requests.json', async () => {
    const root = repo()
    const { out, result } = await build(root)
    assert.equal(result.errors, 0, JSON.stringify(result.messages))
    assert.deepEqual(read(out, 'map.json'), readMap(root).map)
    const requests = read(out, 'requests.json').requests
    assert.deepEqual(Object.keys(requests), ['COV-1'])
    assert.deepEqual(requests['COV-1'], { conflicts: [], stale: [], blockedBy: [], unanchored: ['1'], notAfter: [], errors: 0, ready: false })
  })

  test('the customer site writes neither', async () => {
    const { out } = await build(repo(), { build: 'customer' })
    assert.ok(fs.existsSync(path.join(out, 'catalog.json')))
    assert.ok(!fs.existsSync(path.join(out, 'map.json')))
    assert.ok(!fs.existsSync(path.join(out, 'requests.json')))
  })

  test('with no map.yml, no map.json and no problem', async () => {
    const root = repo()
    fs.rmSync(path.join(root, 'metafore/map.yml'))
    const { out, result } = await build(root)
    assert.deepEqual(result.messages.filter((m) => m.file === 'metafore/map.yml'), [])
    assert.ok(!fs.existsSync(path.join(out, 'map.json')))
    assert.ok(fs.existsSync(path.join(out, 'requests.json')))
  })

  test('a map error fails the team site, which then writes no map.json', async () => {
    const root = repo({ 'metafore/map.yml': 'title: T\ndistricts:\n  - {id: a, name: A, at: [0, 0], size: [1, 1]}\nlinks: [[a, b]]\n' })
    const { out, result } = await build(root)
    assert.deepEqual(result.messages.filter((m) => m.file === 'metafore/map.yml').map((m) => [m.level, m.line]), [['error', 4]])
    assert.ok(!fs.existsSync(path.join(out, 'map.json')))
  })

  test('without a root, neither file', async () => {
    const root = repo()
    const out = tmp()
    await site({ books: [{ dir: path.join(root, 'metafore/books/architecture'), branches: [{ version: 'next' }] }], out, pagefind: async () => [] })
    assert.ok(!fs.existsSync(path.join(out, 'map.json')))
    assert.ok(!fs.existsSync(path.join(out, 'requests.json')))
  })

  test('catalog.json gives a page its book\'s label, not one from the book\'s name', async () => {
    const root = repo({
      'metafore/books/architecture/book.yml': 'name: architecture\ntitle: Architecture\n',
      'metafore/books/help/book.yml': 'name: jam\ntitle: Jam manual\nlabel: protophor/\n'
    })
    const { out } = await build(root)
    assert.deepEqual(read(out, 'catalog.json').pages.map((p) => p.label), ['usage/jam/projects', 'protophor/ROOT/concepts/spec-board', 'protophor/projects/agent-context'])
  })

  for (const b of ['team', 'customer']) {
    test(`catalog.json gives each page its label (${b})`, async () => {
      const { out } = await build(repo(), { build: b })
      const labels = Object.fromEntries(read(out, 'catalog.json').pages.map((p) => [`${p.book}/${p.path}`, p.label]))
      assert.deepEqual(labels, {
        'architecture/usage/jam/projects.md': 'arch/usage/jam/projects',
        'jam/concepts/spec-board.md': 'ROOT/concepts/spec-board',
        'jam/projects/agent-context.md': 'projects/agent-context'
      })
    })
  }
})
