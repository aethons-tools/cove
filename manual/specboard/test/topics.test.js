import assert from 'node:assert/strict'
import { existsSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import * as topics from '../src/topics.js'
import { MIXED, fixture, git } from './fixture.js'

const quiet = { log: () => {} }

test('a new topic branches from origin/goal and adds its Changes section', async (t) => {
  const { root } = fixture(t)
  const warnings = []
  const out = await topics.open(root, { topic: 'spec-board', title: 'Write specs together' }, { log: (m) => warnings.push(m) })
  assert.equal(out.reopened, false)
  assert.equal(out.branch, 'manual/goal-spec-board')
  const wt = topics.worktree(root, 'spec-board')
  assert.equal(wt, join(root, '.specboard/worktrees/spec-board'))
  assert.equal(git(wt, 'branch', '--show-current'), 'manual/goal-spec-board')
  assert.equal(git(wt, 'rev-parse', 'HEAD'), git(root, 'rev-parse', 'origin/goal'))
  assert.equal(readFileSync(join(wt, 'docs/modules/ROOT/pages/changes.adoc'), 'utf8'),
    '= Changes\n\n[#older]\n== An older change\n\nIt changed.\n\n[#spec-board]\n== Write specs together\n\n')
  // The manual has no changes.adoc: skipped, with a warning.
  assert.equal(warnings.length, 1)
  assert.match(warnings[0], /manual has no changes\.adoc/)
  assert.deepEqual((await topics.list(root)).map((r) => [r.topic, r.title, r.to]), [['spec-board', 'Write specs together', null]])
})

test('a topic name is [a-z0-9-]+, and an open topic cannot open again', async (t) => {
  const { root } = fixture(t)
  await assert.rejects(topics.open(root, { topic: 'No Good', title: 'x' }, quiet), /\[a-z0-9-\]\+/)
  await assert.rejects(topics.open(root, { topic: '--x', title: 'x' }, quiet), /not starting with -/)
  await topics.open(root, { topic: 'a', title: 'A' }, quiet)
  await assert.rejects(topics.open(root, { topic: 'a', title: 'A' }, quiet), /already open/)
})

test('a topic whose worktree was deleted by hand opens again', async (t) => {
  const { root } = fixture(t)
  await topics.open(root, { topic: 'lost', title: 'Lost' }, quiet)
  rmSync(topics.worktree(root, 'lost'), { recursive: true, force: true })
  const out = await topics.open(root, { topic: 'lost', title: 'Lost' }, quiet)
  assert.equal(out.reopened, true)
  assert.ok(existsSync(topics.worktree(root, 'lost')))
})

test('a topic whose branch is on origin reopens from it', async (t) => {
  const { tmp, origin, root } = fixture(t)
  // Someone else's clone pushed the topic's branch.
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', origin, other)
  git(other, 'checkout', '--quiet', '-b', 'manual/goal-pushed', 'origin/goal')
  writeFileSync(join(other, 'docs/modules/ROOT/pages/manual.adoc'), '= Manual\n\nEdited.\n')
  git(other, 'commit', '--quiet', '-am', 'edit')
  git(other, 'push', '--quiet', 'origin', 'manual/goal-pushed')

  const out = await topics.open(root, { topic: 'pushed', title: 'Pushed' }, quiet)
  assert.equal(out.reopened, true)
  const wt = topics.worktree(root, 'pushed')
  assert.equal(git(wt, 'rev-parse', 'HEAD'), git(other, 'rev-parse', 'HEAD'))
  assert.equal(readFileSync(join(wt, 'docs/modules/ROOT/pages/manual.adoc'), 'utf8'), '= Manual\n\nEdited.\n')
  // Reopening adds no second Changes section.
  assert.doesNotMatch(readFileSync(join(wt, 'docs/modules/ROOT/pages/changes.adoc'), 'utf8'), /\[#pushed\]/)
})

test('Close keeps the branch; the topic reopens from it, caught up with origin', async (t) => {
  const { tmp, origin, root } = fixture(t)
  await topics.open(root, { topic: 'later', title: 'Later', to: 'user:ana' }, quiet)
  const wt = topics.worktree(root, 'later')
  await assert.rejects(topics.close(root, 'later'), /not committed/)
  git(wt, 'commit', '--quiet', '-am', 'changes section')
  git(wt, 'push', '--quiet', 'origin', 'manual/goal-later')
  await topics.close(root, 'later')
  assert.equal(existsSync(wt), false)
  assert.deepEqual(await topics.list(root), [])
  assert.ok(git(root, 'rev-parse', '--verify', 'refs/heads/manual/goal-later'))

  // Origin moves on while it is closed.
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', '-b', 'manual/goal-later', origin, other)
  writeFileSync(join(other, 'docs/modules/ROOT/pages/INDEX.adoc'), '= Index\n\nMore.\n')
  git(other, 'commit', '--quiet', '-am', 'more')
  git(other, 'push', '--quiet', 'origin', 'manual/goal-later')

  const out = await topics.open(root, { topic: 'later', title: 'Later' }, quiet)
  assert.equal(out.reopened, true)
  assert.equal(git(wt, 'rev-parse', 'HEAD'), git(other, 'rev-parse', 'HEAD'))
})

test('reopenAll adds back a recorded topic that lost its worktree', async (t) => {
  const { root } = fixture(t)
  await topics.open(root, { topic: 'gone', title: 'Gone', to: 'user:ana' }, quiet)
  git(root, 'worktree', 'remove', '--force', topics.worktree(root, 'gone'))
  assert.deepEqual(await topics.list(root), [])
  await topics.reopenAll(root, quiet)
  assert.deepEqual((await topics.list(root)).map((r) => [r.topic, r.title, r.to]), [['gone', 'Gone', 'user:ana']])
})

test("a topic posts to its own conversation, else the server's", async (t) => {
  const { root } = fixture(t)
  await topics.open(root, { topic: 'own', title: 'Own', to: 'user:ana' }, quiet)
  await topics.open(root, { topic: 'shared', title: 'Shared' }, quiet)
  writeFileSync(join(topics.stateDir(root), 'server.json'), JSON.stringify({ to: 'channel:specs' }))
  assert.equal(await topics.conversation(root, 'own'), 'user:ana')
  assert.equal(await topics.conversation(root, 'shared'), 'channel:specs')
})

test('--change sets a new topic\'s change id, which names its Changes section', async (t) => {
  const { root } = fixture(t)
  await assert.rejects(topics.open(root, { topic: 'x', title: 'X', change: 'no good' }, quiet), /change "no good"/)
  const out = await topics.open(root, { topic: 'short-ids', title: 'Short ids', change: 'COV-123' }, quiet)
  assert.equal(out.change, 'COV-123')
  assert.equal(out.branch, 'manual/goal-short-ids')
  assert.match(readFileSync(join(topics.worktree(root, 'short-ids'), 'docs/modules/ROOT/pages/changes.adoc'), 'utf8'), /\n\[#COV-123\]\n== Short ids\n\n$/)
  assert.equal(await topics.changeOf(root, 'short-ids'), 'COV-123')
  // Without one, the change id is the name.
  assert.equal((await topics.open(root, { topic: 'plain', title: 'Plain' }, quiet)).change, 'plain')
})

test('a reopened topic\'s change id is the Changes section its branch adds', async (t) => {
  const { tmp, origin, root } = fixture(t)
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', origin, other)
  const push = (br, sections) => {
    git(other, 'checkout', '--quiet', '-b', br, 'origin/goal')
    const page = join(other, 'docs/modules/ROOT/pages/changes.adoc')
    writeFileSync(page, readFileSync(page, 'utf8') + sections.map((id) => `\n[#${id}]\n== ${id}\n`).join(''))
    git(other, 'commit', '--quiet', '-am', 'sections')
    git(other, 'push', '--quiet', 'origin', br)
  }
  push('manual/goal-foo', ['COV-123'])
  const out = await topics.open(root, { topic: 'foo', title: 'Foo' }, quiet)
  assert.equal(out.reopened, true)
  assert.equal(out.change, 'COV-123')
  // Closed and reopened, it keeps it.
  await topics.close(root, 'foo')
  assert.equal((await topics.open(root, { topic: 'foo', title: 'Foo' }, quiet)).change, 'COV-123')

  // Two sections: the server asks which, and opens nothing until told.
  push('manual/goal-two', ['COV-1', 'COV-2'])
  await assert.rejects(topics.open(root, { topic: 'two', title: 'Two' }, quiet), /adds the Changes sections COV-1, COV-2: .*--change/)
  assert.ok(!existsSync(topics.worktree(root, 'two')))
  assert.equal((await topics.open(root, { topic: 'two', title: 'Two', change: 'COV-2' }, quiet)).change, 'COV-2')
})

test('a new topic adds a `## <id>: <title>` section to a Markdown book\'s changes.md', async (t) => {
  const { root } = fixture(t, { files: MIXED })
  await topics.open(root, { topic: 'md', title: 'Markdown books', change: 'COV-580' }, quiet)
  assert.equal(readFileSync(join(topics.worktree(root, 'md'), 'docs/changes.md'), 'utf8'),
    '---\n---\n# Changes\n\n## older: An older change\n\nIt changed.\n\n## COV-580: Markdown books\n\n')
})

test('a Markdown book with no changes.md is skipped, with a warning', async (t) => {
  const files = { ...MIXED }
  delete files['docs/changes.md']
  const { root } = fixture(t, { files })
  const warnings = []
  await topics.open(root, { topic: 'md', title: 'Markdown books' }, { log: (m) => warnings.push(m) })
  assert.ok(warnings.some((w) => /docs has no changes\.md/.test(w)), warnings.join('\n'))
})

test('a reopened topic finds its change id from the section it adds to changes.md', async (t) => {
  const { tmp, origin, root } = fixture(t, { files: MIXED })
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', origin, other)
  git(other, 'checkout', '--quiet', '-b', 'manual/goal-md', 'origin/goal')
  const page = join(other, 'docs/changes.md')
  writeFileSync(page, readFileSync(page, 'utf8') + '\n## COV-580: Markdown books\n\nNew.\n')
  git(other, 'commit', '--quiet', '-am', 'section')
  git(other, 'push', '--quiet', 'origin', 'manual/goal-md')
  const out = await topics.open(root, { topic: 'md', title: 'Markdown books' }, quiet)
  assert.equal(out.reopened, true)
  assert.equal(out.change, 'COV-580')
})

test('an AsciiDoc Changes page\'s section ids: on the line above the heading, or at its end', () => {
  const text = '= Changes\n\n[#COV-1]\n== One\n\n[[COV-2]]\n== Two\n\n== Three [[COV-3]]\n\n== Four [#COV-4]\n\n=== Five [[COV-5]]\n\n[#COV-6]\nNot a heading.\n'
  assert.deepEqual([...topics.sectionIds(text)].sort(), ['COV-1', 'COV-2', 'COV-3', 'COV-4'])
})
