// Checkpoints (manual-specboard-checkpoints.md): commits a request and
// pushes its branch two minutes after its last edit, with an Edited-by:
// trailer per editor since the last checkpoint. tidy pauses checkpoints while
// the session squashes, and pushes the result only if its tree is the one it
// started from.
import { execFile } from 'node:child_process'
import { existsSync } from 'node:fs'
import { copyFile, mkdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { join, resolve } from 'node:path'
import { promisify } from 'node:util'
import { git, ok } from './git.js'
import * as config from './config.js'
import * as requests from './requests.js'

export const DELAY = 120_000
// How often the server looks for edits made on disk (the session's own
// tools), which raise no event.
export const SWEEP = 15_000

const stateFile = (root, id) => join(requests.stateDir(root), 'checkpoints', `${id}.json`)

const fail = (status, message) => Object.assign(new Error(message), { status })

// writeAtomic replaces file in one step, so a reader, or a write that
// overlaps it, never sees half of it.
let writes = 0
async function writeAtomic (file, text) {
  const tmp = `${file}.${process.pid}.${++writes}.tmp`
  await writeFile(tmp, text)
  await rename(tmp, file)
}

// create makes the checkpointer for the repository at root. session is the
// name an edit on disk is credited to.
export function create ({ root, session = 'session', delay = DELAY, sweep = SWEEP, log = console.warn, events }) {
  const all = new Map()
  let sweeper = null
  let stopped = false

  const state = (id) => {
    let s = all.get(id)
    if (!s) {
      // editors maps each name to a count of its edits, so a checkpoint
      // forgets only the editors whose edits it committed. touched is the
      // files events (or a merge) changed since the last look, or true for
      // an event that doesn't say which; carried is what the last look's
      // events explained that its fingerprint didn't show yet; suspect is
      // the files it saw change that no event explained yet. error is why
      // the last checkpoint failed; pushed is the commit it last pushed
      // (null for none, undefined until the first look).
      s = { editors: new Map(), seq: 0, timer: null, due: null, tidy: null, lock: Promise.resolve(), fp: null, touched: new Set(), carried: new Set(), suspect: new Set(), error: null, pushed: undefined, loaded: false }
      all.set(id, s)
    }
    return s
  }

  // branchOf is the request's branch, as its record names it.
  const branchOf = async (id) => (await requests.read(root, id))?.branch ?? config.branchOf(await requests.configOf(root, id), id)

  // load reads what a server before a restart left: the editors not yet in
  // a commit, and a tidy in progress.
  const load = async (id) => {
    const s = state(id)
    if (s.loaded) return s
    s.loaded = true
    try {
      const saved = JSON.parse(await readFile(stateFile(root, id), 'utf8'))
      for (const name of saved.editors || []) s.editors.set(name, ++s.seq)
      s.tidy = saved.tidy || null
    } catch (err) {
      if (err.code !== 'ENOENT') log(`specboard: ${id}: ignoring ${stateFile(root, id)}: ${err.message}`)
    }
    return s
  }

  const save = async (id) => {
    const s = state(id)
    await mkdir(join(requests.stateDir(root), 'checkpoints'), { recursive: true })
    await writeAtomic(stateFile(root, id), JSON.stringify({ editors: [...s.editors.keys()], tidy: s.tidy }, null, 2) + '\n')
  }

  // unpushed says whether the request has commits its branch on origin
  // lacks: a request with no branch there yet has none until it has a
  // commit main lacks (one just opened from main pushes nothing).
  const unpushed = async (id, wt, s) => {
    const head = await git(wt, 'rev-parse', 'HEAD')
    if (s.pushed === head) return false
    if (s.pushed) return true
    const { main } = await requests.configOf(root, id)
    return !(await ok(wt, 'merge-base', '--is-ancestor', head, `refs/remotes/origin/${main}`))
  }

  // locked runs fn after the request's earlier checkpoint or tidy step.
  const locked = (id, fn) => {
    const s = state(id)
    const run = s.lock.then(fn)
    s.lock = run.catch(() => {})
    return run
  }

  const schedule = (id, after = delay) => {
    const s = state(id)
    if (stopped) return
    clearTimeout(s.timer)
    s.due = Date.now() + after
    s.timer = setTimeout(() => {
      s.timer = null
      s.due = null
      locked(id, () => checkpoint(id)).catch((err) => log(`specboard: checkpoint ${id}: ${err.message}`))
    }, after)
    s.timer.unref?.()
  }

  // edited records an edit by `by` to files (paths in the worktree; all of
  // them when not given) and moves the request's checkpoint to two minutes
  // from now.
  const edited = async (id, by, { files, event = true } = {}) => {
    const s = await load(id)
    s.editors.set(String(by).replace(/\s+/g, ' ').trim() || session, ++s.seq)
    if (event) explain(s, files)
    await save(id)
    schedule(id)
  }

  // checkpoint commits the request's worktree, if it changed, and pushes
  // its branch. A paused request (a tidy in progress) waits; a push
  // that fails is tried again two minutes later.
  const checkpoint = async (id, { push = true } = {}) => {
    const wt = requests.worktree(root, id)
    if (!existsSync(wt)) {
      all.delete(id)
      return null
    }
    const s = await load(id)
    if (s.tidy) return null
    // A change no event has explained by now is the session's.
    if (s.touched !== true && [...s.suspect].some((f) => !s.touched.has(f))) s.editors.set(session, ++s.seq)
    s.suspect = new Set()
    const seen = new Map(s.editors)
    await git(wt, 'add', '-A', '--', '.', config.UNCHECKED)
    if (!(await ok(wt, 'diff', '--cached', '--quiet'))) {
      const names = seen.size ? [...seen.keys()] : [session]
      await git(wt, 'commit', '--quiet', '--no-verify', '-m', `${id}: checkpoint\n\n` + names.map((n) => `Edited-by: ${n}`).join('\n'))
    }
    for (const [name, n] of seen) if (s.editors.get(name) === n) s.editors.delete(name)
    await save(id)
    if (push) {
      try {
        await integrate(id, wt)
        await git(wt, 'push', '--quiet', 'origin', `HEAD:refs/heads/${await branchOf(id)}`)
        s.pushed = await git(wt, 'rev-parse', 'HEAD')
      } catch (err) {
        s.error = err.message
        schedule(id)
        throw err
      }
      s.error = null
    }
    const sha = await git(wt, 'rev-parse', 'HEAD')
    events?.emit('checkpoint', { id, sha })
    return sha
  }

  // integrate merges what origin's branch has that the request lacks (someone
  // else's push, or one a failed tidy left), and returns origin's commit.
  const integrate = async (id, wt) => {
    const br = await branchOf(id)
    const remote = await remoteHead(root, br)
    if (!remote) return ''
    await git(root, 'fetch', '--quiet', 'origin', `+refs/heads/${br}:refs/remotes/origin/${br}`)
    if (await ok(wt, 'merge-base', '--is-ancestor', remote, 'HEAD')) return remote
    const before = await git(wt, 'rev-parse', 'HEAD')
    // Co-editing applies the merge to the open pages, credited to no one.
    events?.emit('merging', { id })
    try {
      if (!(await ok(wt, 'merge', '--quiet', '--no-verify', '--no-edit', '-m', `${id}: merge ${br} from origin`, remote))) {
        await ok(wt, 'merge', '--abort')
        throw new Error(`origin's ${br} has commits that don't merge with ${id}'s; merge ${remote.slice(0, 7)} by hand in ${wt}`)
      }
    } finally {
      events?.emit('merged', { id })
    }
    explain(state(id), (await git(wt, 'diff', '--name-only', '-z', before, 'HEAD')).split('\0').filter(Boolean))
    return remote
  }

  // look compares the request's worktree with what it was at the last look,
  // and credits a change to a file no event explains by the next look (or
  // checkpoint) to the session: a page operation raises its event only
  // after it writes all its files.
  const look = async (id) => {
    const wt = requests.worktree(root, id)
    if (!existsSync(wt)) return
    const s = await load(id)
    // The server writes a file before its event, so take what events
    // explained after the fingerprint, and keep what this look's diff
    // didn't show for the next look: its file may land after the
    // fingerprint.
    const fp = await fingerprint(wt)
    const fresh = s.touched
    const carried = s.carried
    s.touched = new Set()
    s.carried = new Set()
    const touched = fresh === true || carried === true ? true : new Set([...fresh, ...carried])
    const before = s.fp
    s.fp = fp
    if (before === null) {
      // The first look, at start: pick up what a server before a restart
      // left uncommitted or unpushed.
      const head = await git(wt, 'rev-parse', 'HEAD^{tree}')
      s.pushed = await remoteHead(root, await branchOf(id)).catch(() => null)
      if (s.editors.size || fp !== head || await unpushed(id, wt, s)) {
        if (!s.editors.size && fp !== head) s.editors.set(session, ++s.seq)
        schedule(id)
      }
      return
    }
    const changed = fp === before ? [] : (await git(wt, 'diff-tree', '-r', '--name-only', '-z', before, fp)).split('\0').filter(Boolean)
    s.carried = fresh === true ? (changed.length ? new Set() : true) : new Set([...fresh].filter((f) => !changed.includes(f)))
    const suspect = s.suspect
    s.suspect = touched === true ? new Set() : new Set(changed.filter((f) => !touched.has(f)))
    if (fresh !== true && [...suspect].some((f) => !fresh.has(f))) await edited(id, session, { event: false })
    // A change not yet explained moves the checkpoint, as an edit does.
    else if (s.suspect.size) schedule(id)
  }

  const lookAll = async () => {
    for (const { id } of await requests.list(root)) {
      await locked(id, () => look(id)).catch((err) => log(`specboard: looking at ${id}: ${err.message}`))
    }
  }

  // tidy pauses the request's checkpoints for the session to squash its
  // commits: it commits what is pending and records the tree the result
  // must keep.
  const tidy = (id) => locked(id, async () => {
    const wt = await open(id)
    const s = await load(id)
    if (s.tidy) throw fail(409, `${id} is already being tidied; finish with --done or --abort`)
    await checkpoint(id, { push: false })
    // The lease is origin's branch as the request now contains it, so the
    // squash never drops someone else's push.
    const lease = await integrate(id, wt)
    clearTimeout(s.timer)
    s.timer = null
    s.due = null
    s.tidy = {
      head: await git(wt, 'rev-parse', 'HEAD'),
      tree: await git(wt, 'rev-parse', 'HEAD^{tree}'),
      lease,
    }
    await save(id)
    const { main } = await requests.configOf(root, id)
    await git(root, 'fetch', '--quiet', 'origin', main)
    const base = await git(wt, 'merge-base', 'HEAD', `origin/${main}`)
    const trailers = await git(wt, 'log', '--format=%(trailers:key=Edited-by,valueonly)', `${base}..HEAD`)
    const editedBy = [...new Set(trailers.split('\n').map((l) => l.trim()).filter(Boolean))]
    return { worktree: wt, head: s.tidy.head, base, editedBy }
  })

  // tidyDone pushes the squashed request with --force-with-lease if its tree
  // is the one tidy recorded. A different tree, or a lease origin no longer
  // holds, is refused and the branch goes back to the head tidy started
  // from. Either way checkpoints resume.
  const tidyDone = (id) => locked(id, async () => {
    const wt = await open(id)
    const s = await load(id)
    if (!s.tidy) throw fail(409, `${id} is not being tidied; run just specboard tidy ${id} first`)
    const { head, tree, lease } = s.tidy
    const now = await git(wt, 'rev-parse', 'HEAD^{tree}')
    if (now !== tree) {
      await git(wt, 'reset', '--quiet', '--soft', head)
      await resume(id)
      throw fail(409, `refused: the tidied tree ${now.slice(0, 7)} differs from ${tree.slice(0, 7)}; a tidy changes history, never text. ${id} is back at ${head.slice(0, 7)}`)
    }
    const br = await branchOf(id)
    try {
      await git(wt, 'push', '--quiet', `--force-with-lease=refs/heads/${br}:${lease}`, 'origin', `HEAD:refs/heads/${br}`)
    } catch (err) {
      // Most likely someone pushed during the tidy: put the branch back,
      // and let the next checkpoint, due now, merge their commits.
      await git(wt, 'reset', '--quiet', '--soft', head)
      await resume(id, 0)
      throw fail(409, `${err.message}\nthe push failed (did origin's ${br} move?); ${id} is back at ${head.slice(0, 7)} and its checkpoints resume. Run just specboard tidy ${id} again`)
    }
    s.pushed = await git(wt, 'rev-parse', 'HEAD')
    s.error = null
    await resume(id)
    return { head: s.pushed }
  })

  // tidyAbort puts the branch back where tidy started and resumes.
  const tidyAbort = (id) => locked(id, async () => {
    const wt = await open(id)
    const s = await load(id)
    if (!s.tidy) throw fail(409, `${id} is not being tidied`)
    const { head } = s.tidy
    await git(wt, 'reset', '--quiet', '--soft', head)
    await resume(id)
    return { head }
  })

  // resume lifts a tidy's pause; after is when to checkpoint (always, when
  // given). Otherwise it checkpoints when there is anything to commit or
  // push, or the last checkpoint failed.
  const resume = async (id, after) => {
    const s = state(id)
    s.tidy = null
    await save(id)
    const wt = requests.worktree(root, id)
    if (after !== undefined) schedule(id, after)
    else if (s.editors.size || s.error || await unpushed(id, wt, s) ||
      (await fingerprint(wt)) !== await git(wt, 'rev-parse', 'HEAD^{tree}')) schedule(id)
  }

  const open = async (id) => {
    if (!requests.ID.test(id || '') || !(await requests.read(root, id))) throw fail(404, `no open request ${id}`)
    const wt = requests.worktree(root, id)
    if (!existsSync(wt)) throw fail(404, `no open request ${id}`)
    return wt
  }

  // status is what the screen shows: the last commit, when the next
  // checkpoint is due, whether the worktree has changes not committed or
  // commits not pushed, why the last checkpoint failed, and whether a tidy
  // holds them.
  const status = async (id) => {
    const wt = await open(id)
    const s = await load(id)
    const [sha, at] = (await git(wt, 'log', '-1', '--format=%h %ct')).split(' ')
    // It runs without the request's lock, so it must not take index.lock
    // under a checkpoint's git add.
    const uncommitted = (await git(wt, '--no-optional-locks', 'status', '--porcelain', '--', '.', config.UNCHECKED)) !== ''
    return { sha, at: Number(at) * 1000, due: s.due, uncommitted, unpushed: s.pushed !== undefined && await unpushed(id, wt, s), error: s.error, tidying: !!s.tidy }
  }

  const start = () => {
    if (sweeper || stopped) return
    lookAll()
    sweeper = setInterval(lookAll, sweep)
    sweeper.unref?.()
  }

  const stop = () => {
    stopped = true
    clearInterval(sweeper)
    for (const s of all.values()) clearTimeout(s.timer)
  }

  // opened looks at a request that opened again as at start: a merge with
  // main that opening committed, or what a server before it left, is
  // checkpointed two minutes later.
  const opened = (id) => locked(id, () => {
    const s = state(id)
    Object.assign(s, { fp: null, touched: new Set(), carried: new Set(), suspect: new Set() })
    return look(id)
  })

  return { edited, opened, checkpoint: (id, opts) => locked(id, () => checkpoint(id, opts)), look: (id) => locked(id, () => look(id)), tidy, tidyDone, tidyAbort, status, start, stop }
}

export function mount (app) {
  const cp = create({ root: app.root, session: app.session, log: app.log, events: app.events, ...app.checkpoints })
  app.checkpointer = cp
  // A page event names the files it changed; an image upload, its file.
  for (const ev of ['page-saved', 'page-added', 'page-removed', 'image-added']) {
    app.events.on(ev, ({ id, files, file, by }) => cp.edited(id, by, { files: files || (file && [file]) }).catch((err) => app.log(`specboard: ${id}: ${err.message}`)))
  }
  // A new request's first edit is its request.yml, the opener's; one
  // opened again may have a merge with main to push.
  app.events.on('request-opened', ({ id, created, by }) => {
    const done = created ? cp.edited(id, by) : cp.opened(id)
    done.catch((err) => app.log(`specboard: opening ${id}: ${err.message}`))
  })
  app.events.on('server', (server) => {
    server.on('listening', cp.start)
    server.on('close', cp.stop)
  })
  app.route('GET', '/api/requests/:id/checkpoint', ({ params }) => cp.status(params.id))
  // A tidy commits what is pending, the co-editors' last edits too.
  app.route('POST', '/api/requests/:id/tidy', async ({ params }) => {
    await app.cosync?.flush(params.id)
    return cp.tidy(params.id)
  })
  app.route('POST', '/api/requests/:id/tidy/done', ({ params }) => cp.tidyDone(params.id))
  app.route('POST', '/api/requests/:id/tidy/abort', ({ params }) => cp.tidyAbort(params.id))
}

// call asks the running server (its port is in .specboard/server.json) to
// run a step, for `just specboard tidy`; it comes from the session
// (x-specboard-by).
export async function call (root, path, { body = {}, fetch = globalThis.fetch } = {}) {
  let port
  try {
    port = JSON.parse(await readFile(join(requests.stateDir(root), 'server.json'), 'utf8')).port
  } catch {
    throw new Error('no server: run just specboard serve first')
  }
  let res
  try {
    res = await fetch(`http://127.0.0.1:${port}${path}`, { method: 'POST', headers: { 'content-type': 'application/json', 'x-specboard-by': 'session' }, body: JSON.stringify(body) })
  } catch (err) {
    throw new Error(`no server on port ${port}: ${err.cause?.message || err.message}`)
  }
  const out = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(out.error || `status ${res.status}`)
  return out
}

// explain marks files as changed by an event, not by the session; no
// files means any.
function explain (s, files) {
  if (s.touched === true) return
  if (!files) s.touched = true
  else for (const f of files) s.touched.add(f)
}

async function remoteHead (root, br) {
  const out = await git(root, 'ls-remote', 'origin', `refs/heads/${br}`)
  return out.split(/\s/)[0] || null
}

const exec = promisify(execFile)

// fingerprint is the tree the worktree would commit, written with an index
// of its own so the id's index stays as it is (a tidy may be using it).
async function fingerprint (wt) {
  const index = resolve(wt, await git(wt, 'rev-parse', '--git-path', 'index'))
  const tmp = resolve(wt, await git(wt, 'rev-parse', '--git-path', 'specboard-index'))
  if (existsSync(index)) await copyFile(index, tmp)
  else await rm(tmp, { force: true })
  const env = { ...process.env, GIT_INDEX_FILE: tmp }
  await exec('git', ['add', '-A', '--', '.', config.UNCHECKED], { cwd: wt, env })
  const { stdout } = await exec('git', ['write-tree'], { cwd: wt, env })
  return stdout.trim()
}
