import assert from 'node:assert/strict'
import { existsSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { parse } from 'yaml'
import * as requests from '../src/requests.js'
import { fixture, git } from './fixture.js'

const MANUAL = 'metafore/books/architecture/manual.md'

test('a new request branches from origin/main and writes its request.yml', async (t) => {
  const { root } = fixture(t)
  const out = await requests.create(root, { id: 'COV-700', title: 'Spec board', changelog: 'The board writes requests: on main' })
  assert.equal(out.created, true)
  assert.equal(out.branch, 'manual/request-COV-700')
  const wt = requests.worktree(root, 'COV-700')
  assert.equal(wt, join(root, '.specboard/worktrees/COV-700'))
  assert.equal(git(wt, 'branch', '--show-current'), 'manual/request-COV-700')
  assert.equal(git(wt, 'rev-parse', 'HEAD'), git(root, 'rev-parse', 'origin/main'))
  const yml = readFileSync(join(wt, 'metafore/requests/COV-700/request.yml'), 'utf8')
  assert.deepEqual(parse(yml), { title: 'Spec board', changelog: 'The board writes requests: on main' })
  assert.deepEqual((await requests.list(root)).map((r) => [r.id, r.title, r.changelog]), [['COV-700', 'Spec board', 'The board writes requests: on main']])
})

test('New request refuses a bad id, a missing title or changelog line, and an id that is a request', async (t) => {
  const { root, tmp, origin } = fixture(t)
  await assert.rejects(requests.create(root, { id: 'no good', title: 'x', changelog: 'y' }), /\[A-Za-z0-9_-\]\+/)
  await assert.rejects(requests.create(root, { id: 'COV-9', title: '', changelog: 'y' }), /title/)
  await assert.rejects(requests.create(root, { id: 'COV-9', title: 'x', changelog: 'a\nb' }), /one line/)
  // COV-1 is on main.
  await assert.rejects(requests.create(root, { id: 'COV-1', title: 'x', changelog: 'y' }), /already a request, on main/)
  // COV-2 is on a branch on origin.
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', origin, other)
  git(other, 'push', '--quiet', 'origin', 'HEAD:refs/heads/manual/request-COV-2')
  await assert.rejects(requests.create(root, { id: 'COV-2', title: 'x', changelog: 'y' }), /already a request, on manual\/request-COV-2/)
  await requests.create(root, { id: 'COV-3', title: 'x', changelog: 'y' })
  await assert.rejects(requests.create(root, { id: 'COV-3', title: 'x', changelog: 'y' }), /already open/)
})

test('a request on main with no branch opens on a new branch from origin/main', async (t) => {
  const { root } = fixture(t)
  const out = await requests.open(root, 'COV-1')
  assert.equal(out.created, false)
  const wt = requests.worktree(root, 'COV-1')
  assert.equal(git(wt, 'branch', '--show-current'), 'manual/request-COV-1')
  assert.equal(git(wt, 'rev-parse', 'HEAD'), git(root, 'rev-parse', 'origin/main'))
  assert.equal((await requests.list(root))[0].title, 'One step')
  await assert.rejects(requests.open(root, 'COV-404'), /no request COV-404: not on main, nor on manual\/request-COV-404/)
})

test('a request whose branch is on origin opens from it, with origin/main merged in', async (t) => {
  const { tmp, origin, root } = fixture(t)
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', origin, other)
  git(other, 'checkout', '--quiet', '-b', 'manual/request-COV-5')
  writeFileSync(join(other, 'metafore/requests/COV-1/request.yml'), readFileSync(join(other, 'metafore/requests/COV-1/request.yml'), 'utf8').replace('One step', 'Two steps'))
  git(other, 'commit', '--quiet', '-am', 'edit')
  git(other, 'push', '--quiet', 'origin', 'manual/request-COV-5')
  // main moves on.
  git(other, 'checkout', '--quiet', 'main')
  writeFileSync(join(other, 'README'), 'cove, later\n')
  git(other, 'commit', '--quiet', '-am', 'later')
  git(other, 'push', '--quiet', 'origin', 'main')

  await requests.open(root, 'COV-5')
  const wt = requests.worktree(root, 'COV-5')
  assert.match(readFileSync(join(wt, 'metafore/requests/COV-1/request.yml'), 'utf8'), /Two steps/)
  assert.equal(readFileSync(join(wt, 'README'), 'utf8'), 'cove, later\n')
  assert.equal(git(wt, 'log', '-1', '--format=%s'), 'COV-5: merge origin/main')
})

test('a request whose merge with main conflicts opens nothing and names the files', async (t) => {
  const { tmp, origin, root } = fixture(t)
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', origin, other)
  git(other, 'checkout', '--quiet', '-b', 'manual/request-COV-6')
  writeFileSync(join(other, 'README'), 'mine\n')
  git(other, 'commit', '--quiet', '-am', 'mine')
  git(other, 'push', '--quiet', 'origin', 'manual/request-COV-6')
  git(other, 'checkout', '--quiet', 'main')
  writeFileSync(join(other, 'README'), 'theirs\n')
  git(other, 'commit', '--quiet', '-am', 'theirs')
  git(other, 'push', '--quiet', 'origin', 'main')

  await assert.rejects(requests.open(root, 'COV-6'), /conflicts in README: merge them by hand/)
  assert.equal(existsSync(requests.worktree(root, 'COV-6')), false)
  assert.deepEqual(await requests.list(root), [])
})

test('Close keeps the branch; the request opens again from it, caught up with origin', async (t) => {
  const { tmp, origin, root } = fixture(t)
  await requests.create(root, { id: 'COV-7', title: 'Later', changelog: 'Later' })
  const wt = requests.worktree(root, 'COV-7')
  await assert.rejects(requests.close(root, 'COV-7'), /not committed/)
  git(wt, 'add', '-A')
  git(wt, 'commit', '--quiet', '-m', 'request.yml')
  git(wt, 'push', '--quiet', 'origin', 'manual/request-COV-7')
  await requests.close(root, 'COV-7')
  assert.equal(existsSync(wt), false)
  assert.deepEqual(await requests.list(root), [])
  assert.ok(git(root, 'rev-parse', '--verify', 'refs/heads/manual/request-COV-7'))

  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', '-b', 'manual/request-COV-7', origin, other)
  writeFileSync(join(other, MANUAL), readFileSync(join(other, MANUAL), 'utf8') + '\nMore.\n')
  git(other, 'commit', '--quiet', '-am', 'more')
  git(other, 'push', '--quiet', 'origin', 'manual/request-COV-7')

  await requests.open(root, 'COV-7')
  assert.equal(git(wt, 'rev-parse', 'HEAD'), git(other, 'rev-parse', 'HEAD'))
})

test('available lists the requests on main and the request branches on origin', async (t) => {
  const { root } = fixture(t)
  await requests.create(root, { id: 'COV-8', title: 'x', changelog: 'y' })
  git(requests.worktree(root, 'COV-8'), 'push', '--quiet', 'origin', 'HEAD:refs/heads/manual/request-COV-8')
  git(root, 'push', '--quiet', 'origin', 'origin/main:refs/heads/manual/request-COV-1')
  git(root, 'push', '--quiet', 'origin', 'origin/main:refs/heads/manual/other')
  assert.deepEqual(await requests.available(root), [
    { id: 'COV-1', main: true, branch: true, open: false },
    { id: 'COV-8', main: false, branch: true, open: true },
  ])
})

test('reopenAll adds back a recorded request that lost its worktree', async (t) => {
  const { root } = fixture(t)
  await requests.open(root, 'COV-1')
  rmSync(requests.worktree(root, 'COV-1'), { recursive: true, force: true })
  await requests.reopenAll(root, { log: () => {} })
  assert.ok(existsSync(requests.worktree(root, 'COV-1')))
})

test('request_branch names the branch', async (t) => {
  const { root } = fixture(t, { yml: 'request_branch: docs/{id}\n' })
  const out = await requests.create(root, { id: 'COV-9', title: 'x', changelog: 'y' })
  assert.equal(out.branch, 'docs/COV-9')
  assert.deepEqual((await requests.available(root)).map((r) => r.id), ['COV-1'])
})
