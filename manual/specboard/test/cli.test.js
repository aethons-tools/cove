// The book build's commands from source (bin/specboard.js): build, on a
// Markdown book and on an AsciiDoc book, and site. test/dist.test.js runs
// them from bin/specboard.
import assert from 'node:assert/strict'
import { spawn, spawnSync } from 'node:child_process'
import { once } from 'node:events'
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { FILES, fixture, git } from './fixture.js'

const BIN = fileURLToPath(new URL('../bin/specboard.js', import.meta.url))
const skip = !existsSync(fileURLToPath(new URL('../../node_modules/unified/', import.meta.url))) && 'no manual/node_modules: run npm ci in manual/'

// specboard runs bin/specboard.js with args, as `just specboard` does, from
// another folder; no headless Chrome, so a diagram is a note.
export function specboard (args, { bin = [process.execPath, BIN], cwd } = {}) {
  const env = { ...process.env }
  delete env.JAM_BROWSER
  const r = spawnSync(bin[0], [...bin.slice(1), ...args], { cwd, env, encoding: 'utf8' })
  return { code: r.status, out: r.stdout, err: r.stderr }
}

// BOOK is a Markdown book in docs/, with its Changes page.
export const BOOK = {
  'docs/book.yml': 'name: architecture\ntitle: Architecture\n',
  'docs/nav.md': '* [](INDEX.md)\n',
  'docs/INDEX.md': '---\nsummary: The map.\n---\n# Index\n\nOne.\n',
  'docs/changes.md': '---\n---\n# Changes\n\n## COV-1: A change\n\nIt changes.\n',
}

// topic commits a change to docs/INDEX.md on a branch from origin/goal.
function topic (root, name, text) {
  git(root, 'checkout', '--quiet', '-b', name, 'origin/goal')
  writeFileSync(join(root, 'docs/INDEX.md'), text)
  git(root, 'commit', '--quiet', '-am', name)
}

const json = (out) => out.trim().split('\n').filter(Boolean).map((l) => JSON.parse(l))

test('build runs the book build on the Markdown books: messages at their files and lines', { skip, timeout: 60_000 }, (t) => {
  const { root, tmp } = fixture(t, { files: { ...FILES, ...BOOK } })
  // The manual is an AsciiDoc book: build skips it.
  const clean = specboard(['build', '--root', root, '--ref', 'origin/goal'], { cwd: tmp })
  assert.equal(clean.code, 0, clean.err + clean.out)
  assert.equal(clean.out, '')
  // The working tree is main's, with no Markdown book.
  const none = specboard(['build', '--root', root], { cwd: tmp })
  assert.equal(none.code, 2)
  assert.match(none.err, /no Markdown book .* among manual, docs/)

  topic(root, 'broken', '---\nsummary: The map.\n---\n# Index\n\nOne, and [gone](gone.md).\n')
  const broken = specboard(['build', '--root', root, '--json', '--book', 'docs'], { cwd: tmp })
  assert.equal(broken.code, 1)
  assert.deepEqual(json(broken.out).filter((m) => m.level === 'error'), [{ level: 'error', file: 'docs/INDEX.md', line: 6, message: "link to a page that isn't there: gone.md" }])
})

test('build --against compares each book with a ref: a difference with no mark is an error', { skip, timeout: 60_000 }, (t) => {
  const { root, tmp } = fixture(t, { files: { ...FILES, ...BOOK } })
  const build = (...args) => specboard(['build', '--root', root, '--json', ...args], { cwd: tmp })
  topic(root, 'unmarked', '---\nsummary: The map.\n---\n# Index\n\nOne.\n\nTwo.\n')
  const unmarked = build('--ref', 'unmarked', '--against', 'origin/goal')
  assert.equal(unmarked.code, 1)
  // The page's difference, and so COV-1 has no site.
  assert.deepEqual(json(unmarked.out).filter((m) => m.level === 'error'), [
    { level: 'error', file: 'docs/changes.md', line: 5, message: 'COV-1 has no change site: if it shipped, drop its section' },
    { level: 'error', file: 'docs/INDEX.md', line: 8, message: 'changed text with no mark: "Two."' },
  ])

  topic(root, 'marked', '---\nsummary: The map.\n---\n# Index\n\nOne.\n\n:::change{id=COV-1}\nTwo.\n:::\n')
  const marked = build('--ref', 'marked', '--against', 'origin/goal')
  assert.equal(marked.code, 0, marked.out)
  assert.equal(marked.out, '')
  // main has no books.
  const main = build('--ref', 'marked', '--against', 'origin/main')
  assert.equal(main.code, 1)
  assert.deepEqual(json(main.out).filter((m) => m.level === 'error'), [{ level: 'error', file: 'docs/book.yml', line: 1, message: 'the book is not on origin/main: nothing to compare it with' }])
})

test('build with a playbook is Antora\'s generate, for an AsciiDoc book', { skip, timeout: 120_000 }, (t) => {
  const { root, tmp } = fixture(t)
  git(root, 'checkout', '--quiet', 'goal')
  // A UI bundle of one layout, as a folder.
  mkdirSync(join(tmp, 'ui', 'layouts'), { recursive: true })
  writeFileSync(join(tmp, 'ui', 'layouts', 'default.hbs'), '<html><body>{{{page.contents}}}</body></html>\n')
  writeFileSync(join(root, 'manual', 'antora.yml'), FILES['manual/antora.yml'] + 'version: ~\n')
  const playbook = join(root, 'manual', 'site.yml')
  writeFileSync(playbook, `site:\n  title: Books\ncontent:\n  sources:\n  - url: ${root}\n    branches: HEAD\n    start_path: manual\nui:\n  bundle:\n    url: ${join(tmp, 'ui')}\noutput:\n  dir: ${join(tmp, 'out')}\n`)
  // The playbook first, or after Antora's options, as Check gives it.
  for (const args of [[playbook, '--log-level', 'warn'], ['--log-format', 'json', '--log-level', 'warn', playbook]]) {
    rmSync(join(tmp, 'out'), { recursive: true, force: true })
    const r = specboard(['build', ...args], { cwd: tmp })
    assert.equal(r.code, 0, r.err + r.out)
    assert.ok(existsSync(join(tmp, 'out', 'jam', 'index.html')), r.err + r.out)
  }
})

// release adds a release branch to the fixture's origin, from goal, with
// the book's first page changed so the versions differ.
function release (seed) {
  git(seed, 'checkout', '--quiet', '-b', 'release', 'goal')
  writeFileSync(join(seed, 'docs/INDEX.md'), '---\nsummary: The map.\n---\n# Index\n\nReleased.\n')
  git(seed, 'commit', '--quiet', '-am', 'release')
  git(seed, 'push', '--quiet', 'origin', 'release')
}

test('site writes the Markdown books from release, main and goal: the team site, and the customer site from release', { skip, timeout: 120_000 }, (t) => {
  const { root, seed, tmp } = fixture(t, { files: { ...FILES, ...BOOK, 'docs/team.md': '---\ninternal: true\n---\n# Team\n\nOnly the team.\n', 'docs/nav.md': '* [](INDEX.md)\n* [](team.md)\n' } })
  release(seed)
  git(root, 'fetch', '--quiet', 'origin')
  // Checked out, goal is the working tree: an edit not committed is built.
  git(root, 'checkout', '--quiet', 'goal')
  writeFileSync(join(root, 'docs/INDEX.md'), '---\nsummary: The map.\n---\n# Index\n\nThe working tree.\n')
  const out = join(tmp, 'site')
  const team = specboard(['site', '--root', root, '--out', out], { cwd: tmp })
  assert.equal(team.code, 0, team.err + team.out)
  // main has no book: a warning, and no Next.
  assert.match(team.out, /warning: next: .*skipped/)
  assert.match(team.out, /wrote the team site of docs \(released, next, goal\)/)
  const catalog = JSON.parse(readFileSync(join(out, 'catalog.json'), 'utf8'))
  assert.deepEqual(catalog.books, [{ name: 'architecture', title: 'Architecture', versions: [{ name: 'released', prerelease: false }, { name: 'goal', prerelease: true }] }])
  assert.match(readFileSync(join(out, 'architecture/released/INDEX.html'), 'utf8'), /Released\./)
  assert.match(readFileSync(join(out, 'architecture/goal/INDEX.html'), 'utf8'), /The working tree\./)
  assert.ok(existsSync(join(out, 'pagefind')))

  const customerOut = join(tmp, 'customer')
  const customer = specboard(['site', '--root', root, '--customer', '--out', customerOut], { cwd: tmp })
  assert.equal(customer.code, 0, customer.err + customer.out)
  assert.deepEqual(JSON.parse(readFileSync(join(customerOut, 'catalog.json'), 'utf8')).books[0].versions, [{ name: 'released', prerelease: false }])
  assert.ok(!existsSync(join(customerOut, 'architecture/released/team.html')))
  assert.ok(!existsSync(join(customerOut, 'pagefind')))

  // The branches are specboard.yml's.
  writeFileSync(join(root, 'specboard.yml'), 'release: shipped\nchecks: {}\n')
  const none = specboard(['site', '--root', root, '--customer', '--out', join(tmp, 'none')], { cwd: tmp })
  assert.equal(none.code, 2)
  assert.match(none.err, /no branch shipped, nor origin\/shipped/)
  assert.equal(specboard(['site', '--root', root], { cwd: tmp }).code, 2)
})

test('build fails on a folder with no book', { skip }, (t) => {
  const { root, tmp } = fixture(t)
  mkdirSync(join(root, 'docs'), { recursive: true })
  const r = specboard(['build', '--root', root, '--book', 'docs'], { cwd: tmp })
  assert.equal(r.code, 2)
  assert.match(r.err, /no Markdown book \(a folder with a book\.yml\) among docs/)
  // An option's value that ends in .yml is not a playbook: it is the book build's.
  const yml = specboard(['build', '--root', root, '--book', 'docs.yml'], { cwd: tmp })
  assert.equal(yml.code, 2, yml.err + yml.out)
  assert.match(yml.err, /no Markdown book \(a folder with a book\.yml\) among docs\.yml/)
})

test('SIGHUP, the terminal closing, stops the server cleanly, as SIGTERM does', { timeout: 60_000 }, async (t) => {
  const { root, tmp } = fixture(t)
  const server = spawn(process.execPath, [BIN, '--root', root, '--to', 'user:x', '--port', '0'], { cwd: tmp })
  let out = ''
  server.stdout.on('data', (d) => { out += d })
  server.stderr.on('data', (d) => { out += d })
  const exited = once(server, 'exit')
  // Stop it before the fixture's cleanup removes its repository: after hooks
  // run in the order they were added, the fixture's first.
  t.after(async () => {
    if (server.exitCode === null && server.signalCode === null) server.kill('SIGKILL')
    await exited
  })
  for (const end = Date.now() + 30_000; Date.now() < end && server.exitCode === null && !/serving/.test(out);) await new Promise((resolve) => setTimeout(resolve, 50))
  assert.match(out, /serving/)
  server.kill('SIGHUP')
  assert.deepEqual(await exited, [0, null], out)
})
