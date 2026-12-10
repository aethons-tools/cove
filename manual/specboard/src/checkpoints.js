// Checkpoints and Propose: commits and pushes a topic two minutes after its
// last edit, with an Edited-by: trailer per editor since the last checkpoint,
// and pushes the topic's comments file to the branch specboard/<topic>.
// Propose posts to the topic's conversation and waits in `pending`; tidy
// pauses checkpoints while the session squashes, and pushes the result only
// if its tree is the one it started from.
import { execFile } from 'node:child_process'
import { existsSync } from 'node:fs'
import { copyFile, mkdir, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises'
import { join, resolve } from 'node:path'
import { promisify } from 'node:util'
import { git, ok } from './git.js'
import * as topics from './topics.js'

export const DELAY = 120_000
// How often the server looks for edits made on disk (the session's own
// tools), which raise no event.
export const SWEEP = 15_000

const stateFile = (root, topic) => join(topics.stateDir(root), 'checkpoints', `${topic}.json`)
const proposalsDir = (root) => join(topics.stateDir(root), 'proposals')
export const commentsFile = (root, topic) => join(topics.stateDir(root), 'comments', `${topic}.json`)
export const commentsBranch = (topic) => `specboard/${topic}`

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
// name an edit on disk is credited to; post(to, text) sends to a
// conversation.
export function create ({ root, session = 'session', delay = DELAY, sweep = SWEEP, log = console.warn, post, events }) {
  const all = new Map()
  let sweeper = null
  let stopped = false

  const state = (topic) => {
    let s = all.get(topic)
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
      all.set(topic, s)
    }
    return s
  }

  // branchOf is the topic's branch, as its record names it.
  const branchOf = async (topic) => (await topics.read(root, topic))?.branch ?? topics.branch(topic)

  // load reads what a server before a restart left: the editors not yet in
  // a commit, and a tidy in progress.
  const load = async (topic) => {
    const s = state(topic)
    if (s.loaded) return s
    s.loaded = true
    try {
      const saved = JSON.parse(await readFile(stateFile(root, topic), 'utf8'))
      for (const name of saved.editors || []) s.editors.set(name, ++s.seq)
      s.tidy = saved.tidy || null
    } catch (err) {
      if (err.code !== 'ENOENT') log(`specboard: ${topic}: ignoring ${stateFile(root, topic)}: ${err.message}`)
    }
    return s
  }

  const save = async (topic) => {
    const s = state(topic)
    await mkdir(join(topics.stateDir(root), 'checkpoints'), { recursive: true })
    await writeAtomic(stateFile(root, topic), JSON.stringify({ editors: [...s.editors.keys()], tidy: s.tidy }, null, 2) + '\n')
  }

  // locked runs fn after the topic's earlier checkpoint or tidy step.
  const locked = (topic, fn) => {
    const s = state(topic)
    const run = s.lock.then(fn)
    s.lock = run.catch(() => {})
    return run
  }

  const schedule = (topic, after = delay) => {
    const s = state(topic)
    if (stopped) return
    clearTimeout(s.timer)
    s.due = Date.now() + after
    s.timer = setTimeout(() => {
      s.timer = null
      s.due = null
      locked(topic, () => checkpoint(topic)).catch((err) => log(`specboard: checkpoint ${topic}: ${err.message}`))
    }, after)
    s.timer.unref?.()
  }

  // edited records an edit by `by` to files (paths in the worktree; all of
  // them when not given) and moves the topic's checkpoint to two minutes
  // from now.
  const edited = async (topic, by, { files, event = true } = {}) => {
    const s = await load(topic)
    s.editors.set(String(by).replace(/\s+/g, ' ').trim() || session, ++s.seq)
    if (event) explain(s, files)
    await save(topic)
    schedule(topic)
  }

  // checkpoint commits the topic's worktree, if it changed, and pushes its
  // branch and comments. A paused topic (a tidy in progress) waits; a push
  // that fails is tried again two minutes later.
  const checkpoint = async (topic, { push = true } = {}) => {
    const wt = topics.worktree(root, topic)
    if (!existsSync(wt)) {
      all.delete(topic)
      return null
    }
    const s = await load(topic)
    if (s.tidy) return null
    // A change no event has explained by now is the session's.
    if (s.touched !== true && [...s.suspect].some((f) => !s.touched.has(f))) s.editors.set(session, ++s.seq)
    s.suspect = new Set()
    const seen = new Map(s.editors)
    await git(wt, 'add', '-A')
    if (!(await ok(wt, 'diff', '--cached', '--quiet'))) {
      const names = seen.size ? [...seen.keys()] : [session]
      await git(wt, 'commit', '--quiet', '--no-verify', '-m', `${topic}: checkpoint\n\n` + names.map((n) => `Edited-by: ${n}`).join('\n'))
    }
    for (const [name, n] of seen) if (s.editors.get(name) === n) s.editors.delete(name)
    await save(topic)
    if (push) {
      try {
        await integrate(topic, wt)
        await git(wt, 'push', '--quiet', 'origin', `HEAD:refs/heads/${await branchOf(topic)}`)
        s.pushed = await git(wt, 'rev-parse', 'HEAD')
        await pushComments(topic)
      } catch (err) {
        s.error = err.message
        schedule(topic)
        throw err
      }
      s.error = null
    }
    const sha = await git(wt, 'rev-parse', 'HEAD')
    events?.emit('checkpoint', { topic, sha })
    return sha
  }

  // integrate merges what origin's branch has that the topic lacks (someone
  // else's push, or one a failed tidy left), and returns origin's commit.
  const integrate = async (topic, wt) => {
    const br = await branchOf(topic)
    const remote = await remoteHead(root, br)
    if (!remote) return ''
    await git(root, 'fetch', '--quiet', 'origin', `+refs/heads/${br}:refs/remotes/origin/${br}`)
    if (await ok(wt, 'merge-base', '--is-ancestor', remote, 'HEAD')) return remote
    // The push may merge goal: fetch it, so the topic's change marks compare
    // with the goal it now contains (marks.js).
    await ok(root, 'fetch', '--quiet', 'origin', (await topics.configOf(root, topic)).goal)
    const before = await git(wt, 'rev-parse', 'HEAD')
    // Co-editing applies the merge to the open pages, credited to no one.
    events?.emit('merging', { topic })
    try {
      if (!(await ok(wt, 'merge', '--quiet', '--no-verify', '--no-edit', '-m', `${topic}: merge ${br} from origin`, remote))) {
        await ok(wt, 'merge', '--abort')
        throw new Error(`origin's ${br} has commits that don't merge with ${topic}'s; merge ${remote.slice(0, 7)} by hand in ${wt}`)
      }
    } finally {
      events?.emit('merged', { topic })
    }
    explain(state(topic), (await git(wt, 'diff', '--name-only', '-z', before, 'HEAD')).split('\0').filter(Boolean))
    return remote
  }

  // pushComments pushes .specboard/comments/<topic>.json, the one file on
  // the branch specboard/<topic>, when it differs from what origin has.
  const pushComments = async (topic) => {
    const file = commentsFile(root, topic)
    if (!existsSync(file)) return
    const br = commentsBranch(topic)
    const blob = await git(root, 'hash-object', '-w', file)
    const tree = await gitIn(root, `100644 blob ${blob}\t${topic}.json\n`, 'mktree')
    const parent = await remoteHead(root, br)
    if (parent) {
      await git(root, 'fetch', '--quiet', 'origin', `+refs/heads/${br}:refs/remotes/origin/${br}`)
      if ((await git(root, 'rev-parse', `${parent}^{tree}`)) === tree) return
    }
    const commit = await git(root, 'commit-tree', tree, ...(parent ? ['-p', parent] : []), '-m', `${topic}: comments`)
    await git(root, 'push', '--quiet', 'origin', `${commit}:refs/heads/${br}`)
  }

  // look compares the topic's worktree with what it was at the last look,
  // and credits a change to a file no event explains by the next look (or
  // checkpoint) to the session: a page operation raises its event only
  // after it writes all its files.
  const look = async (topic) => {
    const wt = topics.worktree(root, topic)
    if (!existsSync(wt)) return
    const s = await load(topic)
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
      const pushed = await remoteHead(root, await branchOf(topic)).catch(() => null)
      s.pushed = pushed
      if (s.editors.size || fp !== head || pushed !== await git(wt, 'rev-parse', 'HEAD')) {
        if (!s.editors.size && fp !== head) s.editors.set(session, ++s.seq)
        schedule(topic)
      }
      return
    }
    const changed = fp === before ? [] : (await git(wt, 'diff-tree', '-r', '--name-only', '-z', before, fp)).split('\0').filter(Boolean)
    s.carried = fresh === true ? (changed.length ? new Set() : true) : new Set([...fresh].filter((f) => !changed.includes(f)))
    const suspect = s.suspect
    s.suspect = touched === true ? new Set() : new Set(changed.filter((f) => !touched.has(f)))
    if (fresh !== true && [...suspect].some((f) => !fresh.has(f))) await edited(topic, session, { event: false })
    // A change not yet explained moves the checkpoint, as an edit does.
    else if (s.suspect.size) schedule(topic)
  }

  const lookAll = async () => {
    for (const { topic } of await topics.list(root)) {
      await locked(topic, () => look(topic)).catch((err) => log(`specboard: looking at ${topic}: ${err.message}`))
    }
  }

  // tidy pauses the topic's checkpoints for the session to squash its
  // commits: it commits what is pending and records the tree the result
  // must keep.
  const tidy = (topic) => locked(topic, async () => {
    const wt = await open(topic)
    const s = await load(topic)
    if (s.tidy) throw fail(409, `${topic} is already being tidied; finish with --done or --abort`)
    await checkpoint(topic, { push: false })
    // The lease is origin's branch as the topic now contains it, so the
    // squash never drops someone else's push.
    const lease = await integrate(topic, wt)
    clearTimeout(s.timer)
    s.timer = null
    s.due = null
    s.tidy = {
      head: await git(wt, 'rev-parse', 'HEAD'),
      tree: await git(wt, 'rev-parse', 'HEAD^{tree}'),
      lease,
    }
    await save(topic)
    const { goal } = await topics.configOf(root, topic)
    await git(root, 'fetch', '--quiet', 'origin', goal)
    const base = await git(wt, 'merge-base', 'HEAD', `origin/${goal}`)
    const trailers = await git(wt, 'log', '--format=%(trailers:key=Edited-by,valueonly)', `${base}..HEAD`)
    const editedBy = [...new Set(trailers.split('\n').map((l) => l.trim()).filter(Boolean))]
    return { worktree: wt, head: s.tidy.head, base, editedBy }
  })

  // tidyDone pushes the squashed topic with --force-with-lease if its tree
  // is the one tidy recorded. A different tree, or a lease origin no longer
  // holds, is refused and the branch goes back to the head tidy started
  // from. Either way checkpoints resume.
  const tidyDone = (topic) => locked(topic, async () => {
    const wt = await open(topic)
    const s = await load(topic)
    if (!s.tidy) throw fail(409, `${topic} is not being tidied; run just specboard tidy ${topic} first`)
    const { head, tree, lease } = s.tidy
    const now = await git(wt, 'rev-parse', 'HEAD^{tree}')
    if (now !== tree) {
      await git(wt, 'reset', '--quiet', '--soft', head)
      await resume(topic)
      throw fail(409, `refused: the tidied tree ${now.slice(0, 7)} differs from ${tree.slice(0, 7)}; a tidy changes history, never text. ${topic} is back at ${head.slice(0, 7)}`)
    }
    const br = await branchOf(topic)
    try {
      await git(wt, 'push', '--quiet', `--force-with-lease=refs/heads/${br}:${lease}`, 'origin', `HEAD:refs/heads/${br}`)
    } catch (err) {
      // Most likely someone pushed during the tidy: put the branch back,
      // and let the next checkpoint, due now, merge their commits.
      await git(wt, 'reset', '--quiet', '--soft', head)
      await resume(topic, 0)
      throw fail(409, `${err.message}\nthe push failed (did origin's ${br} move?); ${topic} is back at ${head.slice(0, 7)} and its checkpoints resume. Run just specboard tidy ${topic} again`)
    }
    s.pushed = await git(wt, 'rev-parse', 'HEAD')
    s.error = null
    await pushComments(topic)
    await resume(topic)
    return { head: s.pushed }
  })

  // tidyAbort puts the branch back where tidy started and resumes.
  const tidyAbort = (topic) => locked(topic, async () => {
    const wt = await open(topic)
    const s = await load(topic)
    if (!s.tidy) throw fail(409, `${topic} is not being tidied`)
    const { head } = s.tidy
    await git(wt, 'reset', '--quiet', '--soft', head)
    await resume(topic)
    return { head }
  })

  // resume lifts a tidy's pause; after is when to checkpoint (always, when
  // given). Otherwise it checkpoints when there is anything to commit or
  // push, or the last checkpoint failed.
  const resume = async (topic, after) => {
    const s = state(topic)
    s.tidy = null
    await save(topic)
    const wt = topics.worktree(root, topic)
    if (after !== undefined) schedule(topic, after)
    else if (s.editors.size || s.error || s.pushed !== await git(wt, 'rev-parse', 'HEAD') ||
      (await fingerprint(wt)) !== await git(wt, 'rev-parse', 'HEAD^{tree}')) schedule(topic)
  }

  const open = async (topic) => {
    if (!topics.TOPIC.test(topic || '') || !(await topics.read(root, topic))) throw fail(404, `no open topic ${topic}`)
    const wt = topics.worktree(root, topic)
    if (!existsSync(wt)) throw fail(404, `no open topic ${topic}`)
    return wt
  }

  // propose posts `<name> proposes <topic>` to the topic's conversation
  // and, once posted, leaves it for `pending`.
  const propose = async (topic, by) => {
    await open(topic)
    const text = `${by} proposes ${topic}`
    const to = await topics.conversation(root, topic)
    if (!to) throw fail(409, `${topic} has no conversation to post to`)
    try {
      await post(to, text)
    } catch (err) {
      throw fail(502, `posting to ${to}: ${err.message}`)
    }
    await mkdir(proposalsDir(root), { recursive: true })
    await writeFile(join(proposalsDir(root), `${Date.now()}-${topic}.json`), JSON.stringify({ topic, by }) + '\n')
    return { to, text }
  }

  // status is what the screen shows: the last commit, when the next
  // checkpoint is due, whether the worktree has changes not committed or
  // commits not pushed, why the last checkpoint failed, and whether a tidy
  // holds them.
  const status = async (topic) => {
    const wt = await open(topic)
    const s = await load(topic)
    const [sha, at] = (await git(wt, 'log', '-1', '--format=%h %ct')).split(' ')
    // It runs without the topic's lock, so it must not take index.lock
    // under a checkpoint's git add.
    const uncommitted = (await git(wt, '--no-optional-locks', 'status', '--porcelain')) !== ''
    const unpushed = s.pushed !== undefined && s.pushed !== await git(wt, 'rev-parse', 'HEAD')
    return { sha, at: Number(at) * 1000, due: s.due, uncommitted, unpushed, error: s.error, tidying: !!s.tidy }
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

  // marked records the server's own edit to files (the change marks):
  // explained, so not the session's, and no one's. disk are the files it
  // wrote on disk, [{file, was}], was the text it marked: one that changed
  // since the last look stays unexplained, for the session's edit in it.
  const marked = async (topic, files, disk = []) => {
    const s = await load(topic)
    explain(s, files)
    const wt = topics.worktree(root, topic)
    for (const { file, was } of disk) {
      if (s.fp === null || s.suspect.has(file)) continue
      const then = await exec('git', ['cat-file', 'blob', `${s.fp}:${file}`], { cwd: wt, maxBuffer: 64 << 20 }).then((r) => r.stdout, () => null)
      if (then === was) explain(s, [file])
    }
    await save(topic)
  }

  return { edited, marked, checkpoint: (topic, opts) => locked(topic, () => checkpoint(topic, opts)), look: (topic) => locked(topic, () => look(topic)), tidy, tidyDone, tidyAbort, propose, status, start, stop }
}

export function mount (app) {
  const cp = create({ root: app.root, session: app.session, log: app.log, post: (to, text) => app.post(to, text), events: app.events, ...app.checkpoints })
  app.checkpointer = cp
  const by = (req) => req.headers['x-jam-user'] || 'unknown'
  // A page event names the files it changed; an image upload, its file.
  for (const ev of ['page-saved', 'page-added', 'page-removed', 'image-added']) {
    app.events.on(ev, ({ topic, files, file, by }) => cp.edited(topic, by, { files: files || (file && [file]) }).catch((err) => app.log(`specboard: ${topic}: ${err.message}`)))
  }
  app.events.on('marked', ({ topic, files, disk }) => cp.marked(topic, files, disk).catch((err) => app.log(`specboard: ${topic}: ${err.message}`)))
  // A new topic's first edit is its Changes section; a reopened one may
  // have its comments to bring back.
  app.events.on('topic-opened', ({ topic, reopened, by }) => {
    const done = reopened ? restore(app.root, topic) : cp.edited(topic, by)
    done.catch((err) => app.log(`specboard: opening ${topic}: ${err.message}`))
  })
  app.events.on('server', (server) => {
    server.on('listening', cp.start)
    server.on('close', cp.stop)
  })
  app.route('GET', '/api/topics/:topic/checkpoint', ({ params }) => cp.status(params.topic))
  app.route('POST', '/api/topics/:topic/propose', ({ req, params }) => cp.propose(params.topic, by(req)))
  // A tidy commits what is pending, the co-editors' last edits too.
  app.route('POST', '/api/topics/:topic/tidy', async ({ params }) => {
    await app.cosync?.flush(params.topic)
    return cp.tidy(params.topic)
  })
  app.route('POST', '/api/topics/:topic/tidy/done', ({ params }) => cp.tidyDone(params.topic))
  app.route('POST', '/api/topics/:topic/tidy/abort', ({ params }) => cp.tidyAbort(params.topic))
}

// restore brings back a reopened topic's comments file from its
// specboard/<topic> branch when the file is gone.
export async function restore (root, topic) {
  const file = commentsFile(root, topic)
  if (existsSync(file)) return
  const br = commentsBranch(topic)
  if (!(await remoteHead(root, br))) return
  await git(root, 'fetch', '--quiet', 'origin', `+refs/heads/${br}:refs/remotes/origin/${br}`)
  await mkdir(join(topics.stateDir(root), 'comments'), { recursive: true })
  await writeFile(file, await git(root, 'show', `refs/remotes/origin/${br}:${topic}.json`) + '\n')
}

// pending is each Propose not yet listed, as a line for `just specboard
// pending`; listing one removes it.
export async function pending (root) {
  let names
  try {
    names = (await readdir(proposalsDir(root))).filter((n) => n.endsWith('.json')).sort()
  } catch {
    return []
  }
  const out = []
  for (const name of names) {
    const file = join(proposalsDir(root), name)
    try {
      const { topic, by } = JSON.parse(await readFile(file, 'utf8'))
      out.push(`${by} proposes ${topic}: run just specboard tidy ${topic}`)
    } catch {}
    await rm(file, { force: true })
  }
  return out
}

// call asks the running server (its port is in .specboard/server.json) to
// run a step, for `just specboard tidy` and the session's replies; it
// comes from the session (x-specboard-by).
export async function call (root, path, { body = {}, fetch = globalThis.fetch } = {}) {
  let port
  try {
    port = JSON.parse(await readFile(join(topics.stateDir(root), 'server.json'), 'utf8')).port
  } catch {
    throw new Error('no server: run just specboard --to <target> first')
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

// gitIn runs git with input on stdin.
async function gitIn (cwd, input, ...args) {
  return new Promise((resolve, reject) => {
    const child = execFile('git', args, { cwd }, (err, stdout, stderr) => {
      if (err) reject(new Error(`git ${args.join(' ')}: ${(stderr || err.message).trim()}`))
      else resolve(stdout.trim())
    })
    child.stdin.end(input)
  })
}

// fingerprint is the tree the worktree would commit, written with an index
// of its own so the topic's index stays as it is (a tidy may be using it).
async function fingerprint (wt) {
  const index = resolve(wt, await git(wt, 'rev-parse', '--git-path', 'index'))
  const tmp = resolve(wt, await git(wt, 'rev-parse', '--git-path', 'specboard-index'))
  if (existsSync(index)) await copyFile(index, tmp)
  else await rm(tmp, { force: true })
  const env = { ...process.env, GIT_INDEX_FILE: tmp }
  await exec('git', ['add', '-A'], { cwd: wt, env })
  const { stdout } = await exec('git', ['write-tree'], { cwd: wt, env })
  return stdout.trim()
}
