import assert from 'node:assert/strict'
import { EventEmitter, once } from 'node:events'
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { spawn } from 'node:child_process'
import { join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import * as checkpoints from '../src/checkpoints.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'
import { fixture, git } from './fixture.js'

const quiet = { log: () => {} }
const PAGE = 'docs/modules/ROOT/pages/manual.adoc'

// setup opens the topic `board` and a checkpointer with a 2-minute delay on
// mocked timers.
async function setup (t, opts = {}) {
  const fx = fixture(t)
  await topics.open(fx.root, { topic: 'board', title: 'Board', to: 'user:ana' }, quiet)
  const events = new EventEmitter()
  const posted = []
  const cp = checkpoints.create({ root: fx.root, session: 'j.editor', log: () => {}, events, post: async (to, text) => { posted.push([to, text]) }, ...opts })
  t.after(cp.stop)
  const wt = topics.worktree(fx.root, 'board')
  const edit = (text, file = PAGE) => writeFileSync(join(wt, file), text)
  const message = (rev = 'HEAD') => git(wt, 'log', '-1', '--format=%B', rev)
  const pushed = (ref = 'manual/goal-board') => git(fx.origin, 'rev-parse', ref)
  return { ...fx, cp, events, posted, wt, edit, message, pushed }
}

test('a topic checkpoints two minutes after its last edit, not before', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] })
  const { cp, events, wt, edit, root, pushed } = await setup(t)
  const goal = git(root, 'rev-parse', 'origin/goal')
  edit('= Manual\n\nOne.\n')
  await cp.edited('board', 'ana')
  t.mock.timers.tick(100_000)
  edit('= Manual\n\nTwo.\n')
  await cp.edited('board', 'ana')
  // Two minutes after the first edit, but not after the last: still due.
  t.mock.timers.tick(100_000)
  assert.equal((await cp.status('board')).due, Date.now() + 20_000)
  t.mock.timers.tick(19_999)
  assert.equal(git(wt, 'rev-parse', 'HEAD'), goal)
  const fired = once(events, 'checkpoint')
  t.mock.timers.tick(1)
  const [{ sha }] = await fired
  assert.equal(git(wt, 'rev-parse', 'HEAD^'), goal)
  assert.equal(pushed(), sha)
  assert.equal(git(wt, 'status', '--porcelain'), '')
})

test('a checkpoint has an Edited-by: trailer per editor since the last one', async (t) => {
  const { cp, edit, message, pushed, wt } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('board', 'ana')
  await cp.edited('board', 'bo')
  await cp.edited('board', 'ana')
  const first = await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: ana\nEdited-by: bo')
  assert.equal(pushed(), first)

  edit('= Manual\n\nTwo.\n')
  await cp.edited('board', 'bo')
  await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: bo')
  assert.equal(git(wt, 'rev-parse', 'HEAD^'), first)

  // Nothing changed: no commit.
  const head = git(wt, 'rev-parse', 'HEAD')
  await cp.checkpoint('board')
  assert.equal(git(wt, 'rev-parse', 'HEAD'), head)
})

test("an edit on disk that no event explains is the session's", async (t) => {
  const { cp, edit, message } = await setup(t)
  await cp.look('board')
  edit('= Manual\n\nBy the session.\n')
  // The look only suspects the change; the checkpoint, with no event to
  // explain it, credits the session.
  await cp.look('board')
  await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: j.editor')

  // A person's edit, with its event, is theirs alone.
  await cp.look('board')
  edit('= Manual\n\nBy ana.\n')
  await cp.edited('board', 'ana')
  await cp.look('board')
  await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: ana')

  // A person's save explains only the file it saved: the session's edit to
  // another file in the same window is still the session's.
  await cp.look('board')
  edit('= Manual\n\nBy ana again.\n')
  edit('= Index\n\nBy the session.\n', 'docs/modules/ROOT/pages/INDEX.adoc')
  await cp.edited('board', 'ana', { files: [PAGE] })
  await cp.look('board')
  await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: ana\nEdited-by: j.editor')

  await cp.look('board')
  edit('= Manual\n\nBy ana alone.\n')
  await cp.edited('board', 'ana', { files: [PAGE] })
  await cp.look('board')
  await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: ana')

  // The server writes a file, then raises its event: a save that lands
  // while a look takes its fingerprint is still the person's alone.
  await cp.look('board')
  edit('= Manual\n\nSaved during a look.\n')
  const looking = cp.look('board')
  await cp.edited('board', 'ana', { files: [PAGE] })
  await looking
  await cp.look('board')
  await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: ana')

  // And an event whose file the look didn't see yet explains it at the
  // next look.
  await cp.look('board')
  await cp.edited('board', 'ana', { files: [PAGE] })
  await cp.look('board')
  edit('= Manual\n\nSaved after a look.\n')
  await cp.look('board')
  await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: ana')

  // A page operation raises its event after it writes its files: a look
  // in between leaves them to the next look, which the event explains.
  await cp.look('board')
  edit('= Manual\n\nA new page.\n')
  edit('* xref:manual.adoc[]\n', 'docs/modules/ROOT/nav.adoc')
  await cp.look('board')
  await cp.edited('board', 'ana', { files: [PAGE, 'docs/modules/ROOT/nav.adoc'] })
  await cp.look('board')
  await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: ana')
})

test('change marks the server writes on disk are no one\'s, unless the session changed the page too', async (t) => {
  const { cp, edit, message, wt } = await setup(t)
  const CHANGES = 'docs/modules/ROOT/pages/changes.adoc'
  const read = (file) => readFileSync(join(wt, file), 'utf8')
  // The topic's new Changes section, not yet committed, is the session's.
  await cp.look('board')
  await cp.checkpoint('board')
  // ana removes a page; the server marks the Changes page nobody has open.
  await cp.look('board')
  edit('= Manual\n\nBy ana.\n')
  await cp.edited('board', 'ana', { files: [PAGE] })
  const was = read(CHANGES)
  edit(was + '\nchange::board[removed=x.adoc]\n', CHANGES)
  await cp.marked('board', [], [{ file: CHANGES, was }])
  await cp.look('board')
  await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: ana')

  // The session edits a page on disk and the server marks it before a look:
  // the edit, marks and all, is the session's.
  await cp.look('board')
  const edited = '= Index\n\nBy the session.\n'
  edit(edited, 'docs/modules/ROOT/pages/INDEX.adoc')
  edit('= Index\n\n[change=board]\nBy the session.\n', 'docs/modules/ROOT/pages/INDEX.adoc')
  await cp.marked('board', [], [{ file: 'docs/modules/ROOT/pages/INDEX.adoc', was: edited }])
  await cp.look('board')
  await cp.checkpoint('board')
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: j.editor')
})

test('merging origin\'s topic branch fetches goal, which the change marks compare with', async (t) => {
  const { cp, edit, root, seed, origin } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('board', 'ana')
  await cp.checkpoint('board')
  // goal moves on, and origin's topic branch merges it.
  writeFileSync(join(seed, 'docs/modules/ROOT/pages/INDEX.adoc'), '= Index\n\n[change=cov-9]\nNew on goal.\n')
  git(seed, 'commit', '--quiet', '-am', 'cov-9')
  git(seed, 'push', '--quiet', 'origin', 'goal')
  git(seed, 'fetch', '--quiet', 'origin', 'manual/goal-board')
  git(seed, 'checkout', '--quiet', '-b', 'board', 'origin/manual/goal-board')
  git(seed, 'merge', '--quiet', '--no-edit', 'goal')
  git(seed, 'push', '--quiet', 'origin', 'HEAD:manual/goal-board')
  edit('= Manual\n\nTwo.\n')
  await cp.edited('board', 'ana')
  await cp.checkpoint('board')
  assert.equal(git(root, 'rev-parse', 'origin/goal'), git(origin, 'rev-parse', 'goal'))
  const wt = topics.worktree(root, 'board')
  assert.equal(git(wt, 'merge-base', 'HEAD', 'origin/goal'), git(origin, 'rev-parse', 'goal'))
})

test('status tells changes not committed from commits not pushed and a failed checkpoint', async (t) => {
  const { cp, edit, wt, origin, tmp } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('board', 'ana')
  assert.equal((await cp.status('board')).uncommitted, true)
  await cp.checkpoint('board')
  assert.deepEqual([(await cp.status('board')).uncommitted, (await cp.status('board')).error], [false, null])

  // Someone pushes a change that conflicts with the topic's next commit.
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', '-b', 'manual/goal-board', origin, other)
  writeFileSync(join(other, PAGE), '= Manual\n\nTheirs.\n')
  git(other, 'commit', '--quiet', '-am', 'theirs')
  git(other, 'push', '--quiet', 'origin', 'manual/goal-board')
  edit('= Manual\n\nOurs.\n')
  await cp.edited('board', 'ana')
  await assert.rejects(cp.checkpoint('board'), /by hand/)
  const status = await cp.status('board')
  assert.deepEqual([status.uncommitted, status.unpushed], [false, true])
  assert.match(status.error, /by hand/)
  assert.ok(status.due)
  assert.equal(git(wt, 'status', '--porcelain'), '')

  // Merged by hand, a tidy aborted still leaves the retry due; tidied, the
  // topic is pushed and the error goes.
  git(wt, 'merge', '--quiet', '-s', 'ours', '-m', 'merge theirs', 'origin/manual/goal-board')
  await cp.tidy('board')
  await cp.tidyAbort('board')
  assert.ok((await cp.status('board')).due)
  await cp.tidy('board')
  await cp.tidyDone('board')
  const after = await cp.status('board')
  assert.deepEqual([after.uncommitted, after.unpushed, after.error], [false, false, null])
})

test('a commit a tidy made and its abort kept is pushed by the next checkpoint', async (t) => {
  const { cp, edit, wt, pushed } = await setup(t)
  await cp.look('board')
  edit('= Manual\n\nOne.\n')
  await cp.edited('board', 'ana')
  await cp.tidy('board')
  await cp.tidyAbort('board')
  const status = await cp.status('board')
  assert.deepEqual([status.uncommitted, status.unpushed, !!status.due], [false, true, true])
  await cp.checkpoint('board')
  assert.equal(pushed(), git(wt, 'rev-parse', 'HEAD'))
})

test('editors not yet committed survive a restart', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] })
  const { cp, edit, message, root, events } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('board', 'ana')
  cp.stop()

  const again = checkpoints.create({ root, session: 'j.editor', log: () => {}, events, post: async () => {} })
  t.after(again.stop)
  await again.look('board')
  const fired = once(events, 'checkpoint')
  t.mock.timers.tick(120_000)
  await fired
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: ana')
})

test("a checkpoint pushes the topic's comments to specboard/<topic>, and a reopen brings them back", async (t) => {
  const { cp, edit, root, pushed } = await setup(t)
  const file = checkpoints.commentsFile(root, 'board')
  mkdirSync(join(root, '.specboard/comments'), { recursive: true })
  writeFileSync(file, '{"threads":[]}\n')
  edit('= Manual\n\nOne.\n')
  await cp.edited('board', 'ana')
  await cp.checkpoint('board')
  const first = pushed('specboard/board')
  assert.equal(git(root, 'show', `${first}:board.json`), '{"threads":[]}')
  assert.equal(git(root, 'ls-tree', '--name-only', first), 'board.json')

  // Unchanged comments push no new commit; changed ones add one on top.
  await cp.checkpoint('board')
  assert.equal(pushed('specboard/board'), first)
  writeFileSync(file, '{"threads":[1]}\n')
  await cp.checkpoint('board')
  assert.equal(git(root, 'rev-parse', `${pushed('specboard/board')}^`), first)

  rmSync(file)
  await checkpoints.restore(root, 'board')
  assert.equal(readFileSync(file, 'utf8'), '{"threads":[1]}\n')
})

test('tidy refuses a squash that changes the text and puts the branch back', async (t) => {
  const { cp, edit, wt, pushed } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('board', 'ana')
  await cp.checkpoint('board')
  edit('= Manual\n\nTwo.\n')
  await cp.edited('board', 'bo')

  const out = await cp.tidy('board')
  // What was pending is committed, not pushed.
  const head = git(wt, 'rev-parse', 'HEAD')
  assert.equal(out.head, head)
  assert.notEqual(pushed(), head)
  assert.deepEqual(out.editedBy, ['bo', 'ana'])
  assert.equal((await cp.status('board')).tidying, true)

  git(wt, 'reset', '--quiet', '--soft', out.base)
  writeFileSync(join(wt, PAGE), '= Manual\n\nSneaked in.\n')
  git(wt, 'commit', '--quiet', '-am', 'squashed')
  await assert.rejects(cp.tidyDone('board'), (err) => err.status === 409 && /refused/.test(err.message))
  assert.equal(git(wt, 'rev-parse', 'HEAD'), head)
  assert.notEqual(pushed(), git(wt, 'rev-parse', 'HEAD'))
  assert.equal((await cp.status('board')).tidying, false)
})

test('a tidy that keeps the tree is pushed with a lease, and later checkpoints add on top', async (t) => {
  const { cp, edit, wt, origin, pushed, message, tmp } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('board', 'ana')
  await cp.checkpoint('board')
  edit('= Manual\n\nTwo.\n')
  await cp.edited('board', 'bo')
  await cp.checkpoint('board')

  const out = await cp.tidy('board')
  // Checkpoints wait while the session squashes; a person's edit stays in
  // the worktree.
  edit('= Manual\n\nTwo.\n\nThree.\n')
  await cp.edited('board', 'ana')
  assert.equal(await cp.checkpoint('board'), null)
  git(wt, 'reset', '--quiet', '--soft', out.base)
  git(wt, 'commit', '--quiet', '-m', 'Board', '--trailer', 'Edited-by: ana', '--trailer', 'Edited-by: bo')
  const squashed = git(wt, 'rev-parse', 'HEAD')
  assert.deepEqual(await cp.tidyDone('board'), { head: squashed })
  assert.equal(pushed(), squashed)
  assert.equal(git(wt, 'rev-list', '--count', `${out.base}..HEAD`), '1')
  assert.equal(readFileSync(join(wt, PAGE), 'utf8'), '= Manual\n\nTwo.\n\nThree.\n')

  await cp.checkpoint('board')
  assert.equal(git(wt, 'rev-parse', 'HEAD^'), squashed)
  assert.equal(pushed(), git(wt, 'rev-parse', 'HEAD'))
  assert.equal(message(), 'board: checkpoint\n\nEdited-by: ana')

  // Someone else moves the branch during a tidy: the lease refuses the
  // push, the branch goes back, and checkpoints resume at once.
  const started = await cp.tidy('board')
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', '-b', 'manual/goal-board', origin, other)
  const move = (text) => {
    writeFileSync(join(other, 'README'), text)
    git(other, 'commit', '--quiet', '-am', 'moved')
    git(other, 'push', '--quiet', 'origin', 'manual/goal-board')
    return git(other, 'rev-parse', 'HEAD')
  }
  const moved = move('moved\n')
  git(wt, 'commit', '--quiet', '--amend', '-m', 'Board again')
  await assert.rejects(cp.tidyDone('board'), (err) => err.status === 409 && /tidy board again/.test(err.message))
  assert.equal(git(wt, 'rev-parse', 'HEAD'), started.head)
  const status = await cp.status('board')
  assert.equal(status.tidying, false)
  assert.ok(status.due <= Date.now())
  assert.equal(pushed(), moved)

  // The checkpoint merges their commit, and a tidy again keeps it.
  await cp.checkpoint('board')
  assert.equal(git(wt, 'merge-base', '--is-ancestor', moved, 'HEAD'), '')
  assert.equal(readFileSync(join(wt, 'README'), 'utf8'), 'moved\n')
  assert.equal(pushed(), git(wt, 'rev-parse', 'HEAD'))
  move('moved again\n')
  const again = await cp.tidy('board')
  assert.equal(readFileSync(join(wt, 'README'), 'utf8'), 'moved again\n')
  git(wt, 'reset', '--quiet', '--soft', again.base)
  git(wt, 'commit', '--quiet', '-m', 'Board')
  assert.deepEqual(await cp.tidyDone('board'), { head: pushed() })
  assert.equal(readFileSync(join(wt, 'README'), 'utf8'), 'moved again\n')
})

test('Propose posts to the conversation and waits in pending once', async (t) => {
  const { root } = fixture(t)
  const posted = []
  const app = await createApp({ root, to: 'channel:specs', log: () => {}, bundle: async () => 'bundle', checkpoints: { sweep: 3_600_000 } })
  app.post = async (to, text) => { posted.push([to, text]) }
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body, headers = {}) => {
    const res = await fetch(base + path, { method, headers: { 'content-type': 'application/json', ...headers }, body: body && JSON.stringify(body) })
    return { status: res.status, body: await res.json() }
  }
  await call('POST', '/api/topics', { topic: 'board', title: 'Board' }, { 'X-Jam-User': 'ana' })
  assert.deepEqual(await checkpoints.pending(root), [])
  const out = await call('POST', '/api/topics/board/propose', {}, { 'X-Jam-User': 'ana' })
  assert.deepEqual(out, { status: 200, body: { to: 'channel:specs', text: 'ana proposes board' } })
  assert.deepEqual(posted, [['channel:specs', 'ana proposes board']])
  assert.deepEqual(await checkpoints.pending(root), ['ana proposes board: run just specboard tidy board'])
  assert.deepEqual(await checkpoints.pending(root), [])
  assert.equal((await call('POST', '/api/topics/nope/propose', {})).status, 404)

  // The tidy routes `just specboard tidy` calls; the new topic's Changes
  // section is ana's first edit.
  const wt = topics.worktree(root, 'board')
  const started = await checkpoints.call(root, '/api/topics/board/tidy')
  assert.equal(started.worktree, wt)
  assert.deepEqual(started.editedBy, ['ana'])
  assert.equal((await call('GET', '/api/topics/board/checkpoint')).body.tidying, true)
  await assert.rejects(checkpoints.call(root, '/api/topics/board/tidy'), /already being tidied/)
  assert.deepEqual(await checkpoints.call(root, '/api/topics/board/tidy/done'), { head: git(wt, 'rev-parse', 'HEAD') })
  assert.ok(existsSync(wt))

  // A dropped image is the person's, as a save is.
  const image = 'docs/modules/ROOT/images/board.png'
  await app.checkpointer.look('board')
  mkdirSync(join(wt, 'docs/modules/ROOT/images'), { recursive: true })
  writeFileSync(join(wt, image), 'png')
  app.events.emit('image-added', { topic: 'board', file: image, by: 'bo' })
  await app.checkpointer.look('board')
  await app.checkpointer.checkpoint('board')
  assert.equal(git(wt, 'log', '-1', '--format=%(trailers:key=Edited-by,valueonly)'), 'bo')
})

test('a Propose that fails to post never shows in pending', async (t) => {
  const { root, cp } = await setup(t, { post: async () => { throw new Error('squawks down') } })
  await assert.rejects(cp.propose('board', 'ana'), (err) => err.status === 502 && /squawks down/.test(err.message))
  await topics.open(root, { topic: 'quiet', title: 'Quiet', to: null }, quiet)
  await assert.rejects(cp.propose('quiet', 'ana'), (err) => err.status === 409 && /no conversation/.test(err.message))
  assert.deepEqual(await checkpoints.pending(root), [])
})

test('the server starts when origin is out of reach', async (t) => {
  const { root, tmp } = fixture(t)
  await topics.open(root, { topic: 'board', title: 'Board', to: 'user:ana' }, quiet)
  git(root, 'remote', 'set-url', 'origin', join(tmp, 'gone.git'))
  const server = spawn(process.execPath, [fileURLToPath(new URL('../bin/specboard.js', import.meta.url)), '--root', root, '--to', 'user:ana', '--port', '0'])
  let out = ''
  server.stdout.on('data', (d) => { out += d })
  server.stderr.on('data', (d) => { out += d })
  // Whichever comes first, serving, exiting or a minute passing, ends the
  // wait, so a failure fails rather than hangs.
  let done = false
  const exited = once(server, 'exit').then(([code]) => `exited ${code}`)
  const serving = (async () => {
    for (const end = Date.now() + 60_000; !done && Date.now() < end;) {
      if (/serving/.test(out)) return undefined
      await new Promise((resolve) => setTimeout(resolve, 50))
    }
    return 'no "serving" within a minute'
  })()
  let result
  try {
    result = await Promise.race([exited, serving])
  } finally {
    // Stop the server before the fixture's cleanup removes its repository:
    // after hooks run in the order they were added, the fixture's first.
    done = true
    server.kill()
    await exited
  }
  assert.equal(result, undefined, out)
  assert.match(out, /restoring board's comments/)
  assert.match(out, /serving 1 open topics/)
})
