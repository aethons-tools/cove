import assert from 'node:assert/strict'
import { writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { auditArgs, command } from '../src/check.js'
import { DEFAULTS, atMain, branchOf, load, parseConfig } from '../src/config.js'
import * as requests from '../src/requests.js'
import { fixture, git } from './fixture.js'

test('with no specboard.yml, or an empty one, the config is cove\'s layout', async (t) => {
  const cove = {
    main: 'main',
    release: 'release',
    request_branch: 'manual/request-{id}',
    checks: { vale: 'scripts/vale.sh', audit: null },
  }
  assert.deepEqual(parseConfig(null), cove)
  assert.deepEqual(parseConfig(''), cove)
  assert.deepEqual(parseConfig('# nothing\n'), cove)
  assert.deepEqual(DEFAULTS, cove)
  const { root } = fixture(t)
  assert.deepEqual(await load(root), cove)
  assert.equal(branchOf(DEFAULTS, 'COV-700'), 'manual/request-COV-700')
})

test('specboard.yml sets each key; a key it omits keeps its default', () => {
  assert.equal(parseConfig('main: trunk\n').main, 'trunk')
  assert.equal(parseConfig('release: shipped\n').release, 'shipped')
  assert.equal(parseConfig('request_branch: spec/{id}\n').request_branch, 'spec/{id}')
  assert.deepEqual({ ...parseConfig('main: trunk\n'), main: 'main' }, DEFAULTS)
  // checks names what Check runs: one it omits is skipped, and so is a vale of "".
  assert.deepEqual(parseConfig('checks:\n  vale: bin/lint --strict\n').checks, { vale: 'bin/lint --strict', audit: null })
  assert.deepEqual(parseConfig('checks:\n  vale: ""\n').checks, { vale: null, audit: null })
  assert.deepEqual(parseConfig('checks:\n  audit:\n    path: site/\n').checks, { vale: null, audit: { path: 'site', exclude: [], repo_url: null } })
  const audit = parseConfig('checks:\n  audit: {path: metafore/books/architecture, exclude: [nav.md], repo_url: https://x.test/blob/main}\n').checks.audit
  assert.deepEqual(audit, { path: 'metafore/books/architecture', exclude: ['nav.md'], repo_url: 'https://x.test/blob/main' })
  assert.deepEqual(auditArgs(audit), ['metafore/books/architecture', '--exclude', 'nav.md', '--repo-url', 'https://x.test/blob/main'])
  assert.deepEqual(parseConfig('checks: {}\n').checks, { vale: null, audit: null })
  assert.deepEqual(parseConfig('checks:\n').checks, { vale: null, audit: null })
})

test('specboard.yml refuses unknown keys, the keys it no longer reads, and values of the wrong kind', () => {
  for (const [text, err] of [
    ['- a\n', /not a mapping/],
    ['branch: x\n', /unknown key branch \(the keys are main, release, request_branch, checks\)/],
    ['books: [manual, docs]\n', /books: the whiteboard no longer reads it/],
    ['playbook: manual/antora-playbook.yml\n', /playbook: the whiteboard no longer reads it/],
    ['goal: goal\n', /goal: the whiteboard no longer reads it/],
    ['topic_branch: manual/goal-{topic}\n', /topic_branch: the whiteboard no longer reads it/],
    ['main: -x\n', /main: a branch/],
    ['main: [x]\n', /main: a branch/],
    ['release: a..b\n', /release: a branch/],
    ['request_branch: spec/board\n', /\{id\}/],
    ['request_branch: spec/{id}/{x}\n', /\{id\}/],
    ['checks: [vale]\n', /checks: a mapping/],
    ['checks: {lint: x}\n', /unknown key lint/],
    ['checks: {vale: 3}\n', /checks\.vale: a command/],
    ['checks: {audit: {exclude: [a]}}\n', /checks\.audit\.path/],
    ['checks: {audit: {path: d, exclude: a}}\n', /checks\.audit\.exclude/],
    ['checks: {audit: {path: d, skip: a}}\n', /unknown key skip/],
  ]) {
    assert.throws(() => parseConfig(text), err, text)
  }
  assert.throws(() => parseConfig('nope: 1\n', 'specboard.yml on main'), /^Error: specboard\.yml on main: unknown key nope/)
  assert.throws(() => parseConfig('main: [a\n', 'specboard.yml on main'), /^Error: specboard\.yml on main: not YAML: /)
})

test('command runs a checks.vale named by a relative path from the worktree', () => {
  assert.deepEqual(command('/wt', 'scripts/vale.sh --x'), ['/wt/scripts/vale.sh', ['--x']])
  assert.deepEqual(command('/wt', 'vale'), ['vale', []])
  assert.deepEqual(command('/wt', '/opt/vale'), ['/opt/vale', []])
})

test('a request reads specboard.yml from main when it opens: its own change applies to later requests', async (t) => {
  const { root } = fixture(t, { yml: 'request_branch: spec/{id}\n' })
  git(root, 'fetch', '--quiet', 'origin')
  assert.equal((await atMain(root, 'main')).request_branch, 'spec/{id}')
  const out = await requests.create(root, { id: 'COV-10', title: 'x', changelog: 'y' })
  assert.equal(out.branch, 'spec/COV-10')
  assert.equal((await requests.configOf(root, 'COV-10')).request_branch, 'spec/{id}')
  // The request changes specboard.yml: the request keeps the config it opened with.
  const wt = requests.worktree(root, 'COV-10')
  writeFileSync(join(wt, 'specboard.yml'), 'request_branch: other/{id}\n')
  assert.equal((await requests.configOf(root, 'COV-10')).request_branch, 'spec/{id}')
  // A specboard.yml with a key it no longer reads stops the request.
  const { root: old } = fixture(t, { yml: 'goal: goal\n' })
  await assert.rejects(requests.create(old, { id: 'COV-11', title: 'x', changelog: 'y' }), /specboard\.yml: goal: the whiteboard no longer reads it/)
})
