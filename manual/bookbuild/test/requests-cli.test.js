import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { describe, test } from 'node:test'
import { fileURLToPath } from 'node:url'

const CLI = fileURLToPath(new URL('../requests/cli.js', import.meta.url))
const fixture = (name) => fileURLToPath(new URL(name, import.meta.url))

const made = []
process.on('exit', () => {
  for (const dir of made) fs.rmSync(dir, { recursive: true, force: true })
})
// copy returns a new temporary copy of a fixture repository.
function copy (name) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'requests-cli-'))
  made.push(dir)
  fs.cpSync(fixture(name), dir, { recursive: true })
  return dir
}

// run runs the command line with --root and returns {status, stdout, stderr}.
const run = (root, ...args) => spawnSync(process.execPath, [CLI, ...args, '--root', root], { encoding: 'utf8' })

describe('requests/cli.js', () => {
  test('check lists each finding and fails on an error', () => {
    const r = run(fixture('fixture-requests-check'), 'check')
    assert.equal(r.status, 1)
    assert.match(r.stdout, /^error: metafore\/books\/guide\/start\.md:9: self-nested: an anchor of COV-1 inside its own slot 1$/m)
    assert.match(r.stdout, /^error: metafore\/requests\/COV-7: bad-request: /m)
    assert.match(r.stdout, /^info: metafore\/requests\/COV-4\/request\.yml:3: after-blocked: /m)
    assert.match(r.stdout, /^request check: 9 errors, 5 decisions, 1 notes$/m)
  })

  test('check passes with decisions only', () => {
    const r = run(fixture('fixture-requests-overlay'), 'check')
    assert.equal(r.status, 0, r.stdout + r.stderr)
    assert.match(r.stdout, /^decision: .*: conflict: /m)
    assert.match(r.stdout, /^request check: 0 errors/m)
  })

  test('check --json prints the findings and the states', () => {
    const r = run(fixture('fixture-requests-overlay'), 'check', '--json')
    assert.equal(r.status, 0)
    const j = JSON.parse(r.stdout)
    assert.ok(j.problems.some((p) => p.code === 'conflict' && p.req === 'COV-1001'))
    assert.equal(j.states['COV-1000'].ready, true)
    assert.deepEqual(j.states['COV-1001'].conflicts, ['COV-1000'])
  })

  test('apply lands a request and prints what it changed', () => {
    const root = copy('fixture-requests-apply')
    const r = run(root, 'apply', 'COV-2000')
    assert.equal(r.status, 0, r.stderr)
    assert.equal(r.stdout, 'wrote metafore/books/guide/run.md\nwrote metafore/books/guide/new.md\n' +
      'deleted metafore/books/guide/old.md\ndeleted metafore/requests/COV-2000\n')
    assert.ok(!fs.existsSync(path.join(root, 'metafore/requests/COV-2000')))
  })

  test('apply and remove refuse, saying why, and change nothing', () => {
    const root = copy('fixture-requests-apply')
    for (const args of [['apply', 'COV-9999'], ['remove', 'COV-9999']]) {
      const r = run(root, ...args)
      assert.equal(r.status, 1)
      assert.match(r.stderr, new RegExp(`^request: ${args[0]} COV-9999: refused: there's no request COV-9999`))
    }
  })

  test('remove drops a request, and refuses one another is after', () => {
    const root = copy('fixture-requests-apply')
    const refused = run(root, 'remove', 'COV-2000')
    assert.equal(refused.status, 1)
    assert.match(refused.stderr, /^request: remove COV-2000: refused: COV-2001 is after it$/m)
    const r = run(root, 'remove', 'COV-2001')
    assert.equal(r.status, 0, r.stderr)
    assert.match(r.stdout, /^deleted metafore\/requests\/COV-2001$/m)
  })

  test('overlay prints a page with the requests applied and marked', () => {
    const root = fixture('fixture-requests-overlay')
    const r = run(root, 'overlay', 'architecture/plan.md', 'COV-1002')
    assert.equal(r.status, 0, r.stderr)
    assert.match(r.stdout, /::overlay\{req=COV-1000 kind=new\}/)
    assert.match(r.stdout, /from two\]\{req=COV-1002\} different strategies/)
    assert.equal(run(root, 'overlay', 'metafore/books/architecture/plan.md', 'COV-1002').stdout, r.stdout)
  })

  test('overlay refuses a request in conflict, and --all leaves it out', () => {
    const root = fixture('fixture-requests-overlay')
    const r = run(root, 'overlay', 'architecture/plan.md', 'COV-1001')
    assert.equal(r.status, 1)
    assert.match(r.stderr, /refused: COV-1001 is left out: conflict \(COV-1000\)/)
    const all = run(root, 'overlay', 'architecture/plan.md', '--all')
    assert.equal(all.status, 0)
    assert.match(all.stderr, /COV-1001 is left out: conflict/)
    assert.match(all.stdout, /from two\]\{req=COV-1002\} different strategies/)
  })

  test('a bad command line exits 2', () => {
    const root = fixture('fixture-requests-overlay')
    for (const args of [[], ['nope'], ['apply'], ['check', 'x'], ['overlay', 'architecture/plan.md'], ['check', '--all']]) {
      assert.equal(run(root, ...args).status, 2, args.join(' '))
    }
  })
})
