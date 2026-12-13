// The spec whiteboard's commands from source (bin/specboard.js): new, open,
// serve, and the book build's, build and site. test/dist.test.js runs them
// from bin/specboard.
import assert from 'node:assert/strict'
import { spawn, spawnSync } from 'node:child_process'
import { once } from 'node:events'
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { FILES, fixture, git } from './fixture.js'

const BIN = fileURLToPath(new URL('../bin/specboard.js', import.meta.url))
const skip = !existsSync(fileURLToPath(new URL('../../node_modules/unified/', import.meta.url))) && 'no manual/node_modules: run npm ci in manual/'
const INDEX = 'metafore/books/architecture/INDEX.md'

// specboard runs bin/specboard.js with args, as `just specboard` does, from
// another folder; no headless Chrome, so a diagram is a note.
export function specboard (args, { bin = [process.execPath, BIN], cwd } = {}) {
  const env = { ...process.env }
  delete env.JAM_BROWSER
  const r = spawnSync(bin[0], [...bin.slice(1), ...args], { cwd, env, encoding: 'utf8' })
  return { code: r.status, out: r.stdout, err: r.stderr }
}

const json = (out) => out.trim().split('\n').filter(Boolean).map((l) => JSON.parse(l))

test('new and open start and open a request, with or without a server', (t) => {
  const { root, tmp } = fixture(t)
  const made = specboard(['new', 'COV-700', '--title', 'Board', '--changelog', 'A board', '--root', root], { cwd: tmp })
  assert.equal(made.code, 0, made.err)
  assert.match(made.out, /started COV-700 on manual\/request-COV-700 in .*\.specboard\/worktrees\/COV-700/)
  assert.ok(existsSync(join(root, '.specboard/worktrees/COV-700/metafore/requests/COV-700/request.yml')))
  const again = specboard(['new', 'COV-700', '--title', 'Board', '--changelog', 'A board', '--root', root], { cwd: tmp })
  assert.equal(again.code, 2)
  assert.match(again.err, /already open/)
  const opened = specboard(['open', 'COV-1', '--root', root], { cwd: tmp })
  assert.equal(opened.code, 0, opened.err)
  assert.match(opened.out, /opened COV-1 on manual\/request-COV-1/)
  // Without its changelog line, or with the topics' flags, it says how to call it.
  for (const args of [['new', 'COV-2', '--title', 'x'], ['new', 'board', '--title', 'x', '--to', 'user:ana'], ['pending'], ['--to', 'user:ana']]) {
    const r = specboard([...args, '--root', root], { cwd: tmp })
    assert.equal(r.code, 2, args.join(' '))
    assert.match(r.err, /usage: just specboard serve/, args.join(' '))
  }
})

test('serve stops and says so in a repository with no metafore/books/', (t) => {
  const { root, tmp } = fixture(t, { files: { 'docs/INDEX.md': '# Index\n' } })
  const r = specboard(['serve', '--root', root, '--port', '0'], { cwd: tmp })
  assert.equal(r.code, 2)
  assert.match(r.err, /has no metafore\/books\//)
})

test('build runs the book build on the books: messages at their files and lines', { skip, timeout: 60_000 }, (t) => {
  const { root, tmp } = fixture(t)
  const clean = specboard(['build', '--root', root, '--ref', 'origin/main', '--json', '--book', 'metafore/books/help'], { cwd: tmp })
  assert.equal(clean.code, 0, clean.err + clean.out)
  assert.equal(clean.out, '')
  // Without --book, the books in metafore/books/: the architecture book's broken links.
  writeFileSync(join(root, INDEX), '---\nsummary: The map.\n---\n# Index\n\nOne, and [gone](gone.md).\n')
  const broken = specboard(['build', '--root', root, '--json'], { cwd: tmp })
  assert.equal(broken.code, 1)
  assert.deepEqual(json(broken.out).filter((m) => m.level === 'error' && m.file === INDEX), [{ level: 'error', file: INDEX, line: 6, message: "link to a page that isn't there: gone.md" }])
})

test('site writes the books from release and main: the team site, and the customer site from release', { skip, timeout: 120_000 }, (t) => {
  const { root, seed, tmp } = fixture(t, { files: { ...FILES, 'metafore/books/architecture/orphan.md': '---\n---\n# Orphan\n' } })
  git(seed, 'checkout', '--quiet', '-b', 'release')
  writeFileSync(join(seed, INDEX), '---\nsummary: The map.\n---\n# Index\n\nReleased.\n')
  git(seed, 'commit', '--quiet', '-am', 'release')
  git(seed, 'push', '--quiet', 'origin', 'release')
  git(root, 'fetch', '--quiet', 'origin')
  // Checked out, main is the working tree: an edit not committed is built.
  writeFileSync(join(root, INDEX), '---\nsummary: The map.\n---\n# Index\n\nThe working tree.\n')
  const out = join(tmp, 'site')
  const team = specboard(['site', '--root', root, '--out', out], { cwd: tmp })
  assert.equal(team.code, 0, team.err + team.out)
  assert.match(team.out, /wrote the team site of metafore\/books\/architecture, metafore\/books\/help \(released, next\)/)
  const catalog = JSON.parse(readFileSync(join(out, 'catalog.json'), 'utf8'))
  assert.deepEqual(catalog.books.find((b) => b.name === 'architecture').versions.map((v) => v.name), ['released', 'next'])
  assert.match(readFileSync(join(out, 'architecture/released/INDEX.html'), 'utf8'), /Released\./)
  assert.match(readFileSync(join(out, 'architecture/next/INDEX.html'), 'utf8'), /The working tree\./)

  const customerOut = join(tmp, 'customer')
  const customer = specboard(['site', '--root', root, '--customer', '--out', customerOut], { cwd: tmp })
  assert.equal(customer.code, 0, customer.err + customer.out)
  assert.deepEqual(JSON.parse(readFileSync(join(customerOut, 'catalog.json'), 'utf8')).books[0].versions, [{ name: 'released', prerelease: false }])

  // The branches are specboard.yml's.
  writeFileSync(join(root, 'specboard.yml'), 'release: shipped\nchecks: {}\n')
  const none = specboard(['site', '--root', root, '--customer', '--out', join(tmp, 'none')], { cwd: tmp })
  assert.equal(none.code, 2)
  assert.match(none.err, /no branch shipped, nor origin\/shipped/)
  assert.equal(specboard(['site', '--root', root], { cwd: tmp }).code, 2)
})

test('build --requests fails at once on a request that is not there', { skip }, (t) => {
  const { root, tmp } = fixture(t)
  const started = Date.now()
  const r = specboard(['build', '--root', root, '--requests', 'COV-404', '--json'], { cwd: tmp })
  assert.equal(r.code, 2, r.err + r.out)
  assert.equal(r.err.trim(), `specboard: no request COV-404 in ${join(root, 'metafore/requests')}`)
  assert.ok(Date.now() - started < 5_000)
})

test('build fails on a folder with no book', { skip }, (t) => {
  const { root, tmp } = fixture(t)
  mkdirSync(join(root, 'docs'), { recursive: true })
  const r = specboard(['build', '--root', root, '--book', 'docs'], { cwd: tmp })
  assert.equal(r.code, 2)
  assert.match(r.err, /no book \(a folder with a book\.yml\) among docs/)
})

test('SIGHUP, the terminal closing, stops the server cleanly, as SIGTERM does', { timeout: 60_000 }, async (t) => {
  const { root, tmp } = fixture(t)
  const server = spawn(process.execPath, [BIN, 'serve', '--root', root, '--port', '0'], { cwd: tmp })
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
