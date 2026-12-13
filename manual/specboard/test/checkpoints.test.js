import assert from 'node:assert/strict'
import { EventEmitter, once } from 'node:events'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { spawn } from 'node:child_process'
import { join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import * as checkpoints from '../src/checkpoints.js'
import { createApp } from '../src/server.js'
import * as requests from '../src/requests.js'
import { fixture, git } from './fixture.js'

const PAGE = 'metafore/books/architecture/manual.md'
const INDEX = 'metafore/books/architecture/INDEX.md'
const NAV = 'metafore/books/architecture/nav.md'

// setup opens the request COV-1 and a checkpointer with a 2-minute delay
// on mocked timers.
async function setup (t, opts = {}) {
  const fx = fixture(t)
  await requests.open(fx.root, 'COV-1')
  const events = new EventEmitter()
  const cp = checkpoints.create({ root: fx.root, session: 'j.editor', log: () => {}, events, ...opts })
  t.after(cp.stop)
  const wt = requests.worktree(fx.root, 'COV-1')
  const edit = (text, file = PAGE) => writeFileSync(join(wt, file), text)
  const message = (rev = 'HEAD') => git(wt, 'log', '-1', '--format=%B', rev)
  const pushed = (ref = 'manual/request-COV-1') => git(fx.origin, 'rev-parse', ref)
  return { ...fx, cp, events, wt, edit, message, pushed }
}

test('a request checkpoints two minutes after its last edit, not before', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] })
  const { cp, events, wt, edit, root, pushed } = await setup(t)
  const main = git(root, 'rev-parse', 'origin/main')
  edit('= Manual\n\nOne.\n')
  await cp.edited('COV-1', 'ana')
  t.mock.timers.tick(100_000)
  edit('= Manual\n\nTwo.\n')
  await cp.edited('COV-1', 'ana')
  // Two minutes after the first edit, but not after the last: still due.
  t.mock.timers.tick(100_000)
  assert.equal((await cp.status('COV-1')).due, Date.now() + 20_000)
  t.mock.timers.tick(19_999)
  assert.equal(git(wt, 'rev-parse', 'HEAD'), main)
  const fired = once(events, 'checkpoint')
  t.mock.timers.tick(1)
  const [{ sha }] = await fired
  assert.equal(git(wt, 'rev-parse', 'HEAD^'), main)
  assert.equal(pushed(), sha)
  assert.equal(git(wt, 'status', '--porcelain'), '')
})

test('a checkpoint has an Edited-by: trailer per editor since the last one', async (t) => {
  const { cp, edit, message, pushed, wt } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('COV-1', 'ana')
  await cp.edited('COV-1', 'bo')
  await cp.edited('COV-1', 'ana')
  const first = await cp.checkpoint('COV-1')
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: ana\nEdited-by: bo')
  assert.equal(pushed(), first)

  edit('= Manual\n\nTwo.\n')
  await cp.edited('COV-1', 'bo')
  await cp.checkpoint('COV-1')
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: bo')
  assert.equal(git(wt, 'rev-parse', 'HEAD^'), first)

  // Nothing changed: no commit.
  const head = git(wt, 'rev-parse', 'HEAD')
  await cp.checkpoint('COV-1')
  assert.equal(git(wt, 'rev-parse', 'HEAD'), head)
})

test('a checkpoint leaves out the folder Check writes for Vale', async (t) => {
  const { cp, edit, wt } = await setup(t)
  const folder = 'metafore/books/architecture/.specboard-check-0000'
  mkdirSync(join(wt, folder))
  writeFileSync(join(wt, folder, 'manual.md'), 'For Vale.\n')
  assert.equal((await cp.status('COV-1')).uncommitted, false)
  edit('= Manual\n\nOne.\n')
  await cp.edited('COV-1', 'ana')
  await cp.checkpoint('COV-1')
  assert.equal(git(wt, 'ls-files', folder), '')
  assert.equal((await cp.status('COV-1')).uncommitted, false)
})

test("an edit on disk that no event explains is the session's", async (t) => {
  const { cp, edit, message } = await setup(t)
  await cp.look('COV-1')
  edit('= Manual\n\nBy the session.\n')
  // The look only suspects the change; the checkpoint, with no event to
  // explain it, credits the session.
  await cp.look('COV-1')
  await cp.checkpoint('COV-1')
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: j.editor')

  // A person's edit, with its event, is theirs alone.
  await cp.look('COV-1')
  edit('= Manual\n\nBy ana.\n')
  await cp.edited('COV-1', 'ana')
  await cp.look('COV-1')
  await cp.checkpoint('COV-1')
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: ana')

  // A person's save explains only the file it saved: the session's edit to
  // another file in the same window is still the session's.
  await cp.look('COV-1')
  edit('= Manual\n\nBy ana again.\n')
  edit('= Index\n\nBy the session.\n', INDEX)
  await cp.edited('COV-1', 'ana', { files: [PAGE] })
  await cp.look('COV-1')
  await cp.checkpoint('COV-1')
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: ana\nEdited-by: j.editor')

  await cp.look('COV-1')
  edit('= Manual\n\nBy ana alone.\n')
  await cp.edited('COV-1', 'ana', { files: [PAGE] })
  await cp.look('COV-1')
  await cp.checkpoint('COV-1')
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: ana')

  // The server writes a file, then raises its event: a save that lands
  // while a look takes its fingerprint is still the person's alone.
  await cp.look('COV-1')
  edit('= Manual\n\nSaved during a look.\n')
  const looking = cp.look('COV-1')
  await cp.edited('COV-1', 'ana', { files: [PAGE] })
  await looking
  await cp.look('COV-1')
  await cp.checkpoint('COV-1')
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: ana')

  // And an event whose file the look didn't see yet explains it at the
  // next look.
  await cp.look('COV-1')
  await cp.edited('COV-1', 'ana', { files: [PAGE] })
  await cp.look('COV-1')
  edit('= Manual\n\nSaved after a look.\n')
  await cp.look('COV-1')
  await cp.checkpoint('COV-1')
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: ana')

  // A page operation raises its event after it writes its files: a look
  // in between leaves them to the next look, which the event explains.
  await cp.look('COV-1')
  edit('= Manual\n\nA new page.\n')
  edit('* [](manual.md)\n', NAV)
  await cp.look('COV-1')
  await cp.edited('COV-1', 'ana', { files: [PAGE, NAV] })
  await cp.look('COV-1')
  await cp.checkpoint('COV-1')
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: ana')
})

test('status tells changes not committed from commits not pushed and a failed checkpoint', async (t) => {
  const { cp, edit, wt, origin, tmp } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('COV-1', 'ana')
  assert.equal((await cp.status('COV-1')).uncommitted, true)
  await cp.checkpoint('COV-1')
  assert.deepEqual([(await cp.status('COV-1')).uncommitted, (await cp.status('COV-1')).error], [false, null])

  // Someone pushes a change that conflicts with the request's next commit.
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', '-b', 'manual/request-COV-1', origin, other)
  writeFileSync(join(other, PAGE), '= Manual\n\nTheirs.\n')
  git(other, 'commit', '--quiet', '-am', 'theirs')
  git(other, 'push', '--quiet', 'origin', 'manual/request-COV-1')
  edit('= Manual\n\nOurs.\n')
  await cp.edited('COV-1', 'ana')
  await assert.rejects(cp.checkpoint('COV-1'), /by hand/)
  const status = await cp.status('COV-1')
  assert.deepEqual([status.uncommitted, status.unpushed], [false, true])
  assert.match(status.error, /by hand/)
  assert.ok(status.due)
  assert.equal(git(wt, 'status', '--porcelain'), '')

  // Merged by hand, a tidy aborted still leaves the retry due; tidied, the
  // request is pushed and the error goes.
  git(wt, 'merge', '--quiet', '-s', 'ours', '-m', 'merge theirs', 'origin/manual/request-COV-1')
  await cp.tidy('COV-1')
  await cp.tidyAbort('COV-1')
  assert.ok((await cp.status('COV-1')).due)
  await cp.tidy('COV-1')
  await cp.tidyDone('COV-1')
  const after = await cp.status('COV-1')
  assert.deepEqual([after.uncommitted, after.unpushed, after.error], [false, false, null])
})

test('a commit a tidy made and its abort kept is pushed by the next checkpoint', async (t) => {
  const { cp, edit, wt, pushed } = await setup(t)
  await cp.look('COV-1')
  edit('= Manual\n\nOne.\n')
  await cp.edited('COV-1', 'ana')
  await cp.tidy('COV-1')
  await cp.tidyAbort('COV-1')
  const status = await cp.status('COV-1')
  assert.deepEqual([status.uncommitted, status.unpushed, !!status.due], [false, true, true])
  await cp.checkpoint('COV-1')
  assert.equal(pushed(), git(wt, 'rev-parse', 'HEAD'))
})

test('editors not yet committed survive a restart', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] })
  const { cp, edit, message, root, events } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('COV-1', 'ana')
  cp.stop()

  const again = checkpoints.create({ root, session: 'j.editor', log: () => {}, events })
  t.after(again.stop)
  await again.look('COV-1')
  const fired = once(events, 'checkpoint')
  t.mock.timers.tick(120_000)
  await fired
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: ana')
})

test('tidy refuses a squash that changes the text and puts the branch back', async (t) => {
  const { cp, edit, wt, pushed } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('COV-1', 'ana')
  await cp.checkpoint('COV-1')
  edit('= Manual\n\nTwo.\n')
  await cp.edited('COV-1', 'bo')

  const out = await cp.tidy('COV-1')
  // What was pending is committed, not pushed.
  const head = git(wt, 'rev-parse', 'HEAD')
  assert.equal(out.head, head)
  assert.notEqual(pushed(), head)
  assert.deepEqual(out.editedBy, ['bo', 'ana'])
  assert.equal((await cp.status('COV-1')).tidying, true)

  git(wt, 'reset', '--quiet', '--soft', out.base)
  writeFileSync(join(wt, PAGE), '= Manual\n\nSneaked in.\n')
  git(wt, 'commit', '--quiet', '-am', 'squashed')
  await assert.rejects(cp.tidyDone('COV-1'), (err) => err.status === 409 && /refused/.test(err.message))
  assert.equal(git(wt, 'rev-parse', 'HEAD'), head)
  assert.notEqual(pushed(), git(wt, 'rev-parse', 'HEAD'))
  assert.equal((await cp.status('COV-1')).tidying, false)
})

test('a tidy that keeps the tree is pushed with a lease, and later checkpoints add on top', async (t) => {
  const { cp, edit, wt, origin, pushed, message, tmp } = await setup(t)
  edit('= Manual\n\nOne.\n')
  await cp.edited('COV-1', 'ana')
  await cp.checkpoint('COV-1')
  edit('= Manual\n\nTwo.\n')
  await cp.edited('COV-1', 'bo')
  await cp.checkpoint('COV-1')

  const out = await cp.tidy('COV-1')
  // Checkpoints wait while the session squashes; a person's edit stays in
  // the worktree.
  edit('= Manual\n\nTwo.\n\nThree.\n')
  await cp.edited('COV-1', 'ana')
  assert.equal(await cp.checkpoint('COV-1'), null)
  git(wt, 'reset', '--quiet', '--soft', out.base)
  git(wt, 'commit', '--quiet', '-m', 'Board', '--trailer', 'Edited-by: ana', '--trailer', 'Edited-by: bo')
  const squashed = git(wt, 'rev-parse', 'HEAD')
  assert.deepEqual(await cp.tidyDone('COV-1'), { head: squashed })
  assert.equal(pushed(), squashed)
  assert.equal(git(wt, 'rev-list', '--count', `${out.base}..HEAD`), '1')
  assert.equal(readFileSync(join(wt, PAGE), 'utf8'), '= Manual\n\nTwo.\n\nThree.\n')

  await cp.checkpoint('COV-1')
  assert.equal(git(wt, 'rev-parse', 'HEAD^'), squashed)
  assert.equal(pushed(), git(wt, 'rev-parse', 'HEAD'))
  assert.equal(message(), 'COV-1: checkpoint\n\nEdited-by: ana')

  // Someone else moves the branch during a tidy: the lease refuses the
  // push, the branch goes back, and checkpoints resume at once.
  const started = await cp.tidy('COV-1')
  const other = join(tmp, 'other')
  git(tmp, 'clone', '--quiet', '-b', 'manual/request-COV-1', origin, other)
  const move = (text) => {
    writeFileSync(join(other, 'README'), text)
    git(other, 'commit', '--quiet', '-am', 'moved')
    git(other, 'push', '--quiet', 'origin', 'manual/request-COV-1')
    return git(other, 'rev-parse', 'HEAD')
  }
  const moved = move('moved\n')
  git(wt, 'commit', '--quiet', '--amend', '-m', 'Board again')
  await assert.rejects(cp.tidyDone('COV-1'), (err) => err.status === 409 && /tidy COV-1 again/.test(err.message))
  assert.equal(git(wt, 'rev-parse', 'HEAD'), started.head)
  const status = await cp.status('COV-1')
  assert.equal(status.tidying, false)
  assert.ok(status.due <= Date.now())
  assert.equal(pushed(), moved)

  // The checkpoint merges their commit, and a tidy again keeps it.
  await cp.checkpoint('COV-1')
  assert.equal(git(wt, 'merge-base', '--is-ancestor', moved, 'HEAD'), '')
  assert.equal(readFileSync(join(wt, 'README'), 'utf8'), 'moved\n')
  assert.equal(pushed(), git(wt, 'rev-parse', 'HEAD'))
  move('moved again\n')
  const again = await cp.tidy('COV-1')
  assert.equal(readFileSync(join(wt, 'README'), 'utf8'), 'moved again\n')
  git(wt, 'reset', '--quiet', '--soft', again.base)
  git(wt, 'commit', '--quiet', '-m', 'Board')
  assert.deepEqual(await cp.tidyDone('COV-1'), { head: pushed() })
  assert.equal(readFileSync(join(wt, 'README'), 'utf8'), 'moved again\n')
})

test('a new request is its opener\'s first edit, and the tidy routes `just specboard tidy` calls', async (t) => {
  const { root } = fixture(t)
  const app = await createApp({ root, log: () => {}, bundle: async () => 'bundle', checkpoints: { sweep: 3_600_000 } })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body, headers = {}) => {
    const res = await fetch(base + path, { method, headers: { 'content-type': 'application/json', ...headers }, body: body && JSON.stringify(body) })
    return { status: res.status, body: await res.json() }
  }
  const made = await call('POST', '/api/requests', { id: 'COV-20', title: 'Board', changelog: 'A board' }, { 'X-Jam-User': 'ana' })
  assert.equal(made.status, 200, JSON.stringify(made.body))
  const wt = requests.worktree(root, 'COV-20')
  const started = await checkpoints.call(root, '/api/requests/COV-20/tidy')
  assert.equal(started.worktree, wt)
  assert.deepEqual(started.editedBy, ['ana'])
  assert.equal(git(wt, 'log', '-1', '--format=%B'), 'COV-20: checkpoint\n\nEdited-by: ana')
  assert.equal((await call('GET', '/api/requests/COV-20/checkpoint')).body.tidying, true)
  await assert.rejects(checkpoints.call(root, '/api/requests/COV-20/tidy'), /already being tidied/)
  assert.deepEqual(await checkpoints.call(root, '/api/requests/COV-20/tidy/done'), { head: git(wt, 'rev-parse', 'HEAD') })
  assert.equal(git(root, 'ls-remote', 'origin', 'refs/heads/manual/request-COV-20').split(/\s/)[0], git(wt, 'rev-parse', 'HEAD'))
  assert.equal((await call('POST', '/api/requests/COV-404/tidy', {})).status, 404)
})

test('a request opened with origin/main merged in pushes the merge two minutes later', async (t) => {
  t.mock.timers.enable({ apis: ['setTimeout', 'Date'] })
  const { cp, events, wt, root, seed, pushed, edit } = await setup(t)
  await cp.look('COV-1')
  // The branch is on origin; main moves on; the request closes and opens again.
  edit('= Manual\n\nOne.\n')
  await cp.edited('COV-1', 'ana')
  await cp.checkpoint('COV-1')
  writeFileSync(join(seed, 'README'), 'later\n')
  git(seed, 'commit', '--quiet', '-am', 'later')
  git(seed, 'push', '--quiet', 'origin', 'main')
  await requests.close(root, 'COV-1')
  await requests.open(root, 'COV-1')
  assert.equal(git(wt, 'log', '-1', '--format=%s'), 'COV-1: merge origin/main')
  await cp.opened('COV-1')
  assert.equal((await cp.status('COV-1')).unpushed, true)
  const fired = once(events, 'checkpoint')
  t.mock.timers.tick(120_000)
  await fired
  assert.equal(pushed(), git(wt, 'rev-parse', 'HEAD'))
})

test('a request just opened from main has nothing to push', async (t) => {
  const { cp, root } = await setup(t)
  await cp.look('COV-1')
  const status = await cp.status('COV-1')
  assert.deepEqual([status.uncommitted, status.unpushed, status.due], [false, false, null])
  assert.equal(git(root, 'ls-remote', 'origin', 'refs/heads/manual/request-COV-1'), '')
})

test('the server starts when origin is out of reach', async (t) => {
  const { root, tmp } = fixture(t)
  await requests.open(root, 'COV-1')
  git(root, 'remote', 'set-url', 'origin', join(tmp, 'gone.git'))
  const server = spawn(process.execPath, [fileURLToPath(new URL('../bin/specboard.js', import.meta.url)), 'serve', '--root', root, '--port', '0'])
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
  assert.match(out, /serving 1 open requests/)
})
