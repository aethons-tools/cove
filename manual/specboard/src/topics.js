// Topics: one proposal each, a git worktree under .specboard/worktrees/<topic>/
// on its topic branch (specboard.yml's topic_branch, manual/goal-<topic> by
// default). A topic's record (title, conversation, branch, and the config it
// read from goal when it opened) is .specboard/topics/<topic>.json, so `just specboard new` works with or
// without a running server, and the server lists topics from disk.
import { existsSync } from 'node:fs'
import { mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { git, ok } from './git.js'
import { changesPage } from './books.js'
import * as config from './config.js'

export const TOPIC = /^[a-z0-9][a-z0-9-]*$/

export const stateDir = (root) => join(root, '.specboard')
export const worktree = (root, topic) => join(stateDir(root), 'worktrees', topic)
export const branch = (topic, cfg = config.DEFAULTS) => cfg.topic_branch.replaceAll('{topic}', topic)
const record = (root, topic) => join(stateDir(root), 'topics', `${topic}.json`)

// open adds the topic's worktree and returns its record. A topic whose
// branch exists (locally, or on origin) reopens from it; a new one branches
// from origin's goal and adds its section to each book's Changes page. Each
// open reads the topic's config from goal.
export async function open (root, { topic, title, to = null }, { log = console.warn } = {}) {
  if (!TOPIC.test(topic || '')) throw new Error(`topic ${JSON.stringify(topic)}: use [a-z0-9-]+, not starting with -`)
  const wt = worktree(root, topic)
  if (existsSync(wt)) throw new Error(`topic ${topic} is already open`)
  // Forget worktrees whose directory was deleted by hand, so git lets this
  // one be added again.
  await git(root, 'worktree', 'prune')
  const { goal } = await config.load(root)
  await git(root, 'fetch', '--quiet', 'origin', goal)
  const cfg = await config.atGoal(root, goal)
  if (cfg.goal !== goal) await git(root, 'fetch', '--quiet', 'origin', cfg.goal)
  const prev = await read(root, topic)
  const br = prev?.branch ?? branch(topic, cfg)
  const remote = (await git(root, 'ls-remote', '--heads', 'origin', br)) !== ''
  if (remote) await git(root, 'fetch', '--quiet', 'origin', `+refs/heads/${br}:refs/remotes/origin/${br}`)
  const local = await ok(root, 'rev-parse', '--verify', '--quiet', `refs/heads/${br}`)
  await mkdir(join(stateDir(root), 'worktrees'), { recursive: true })
  let reopened = true
  if (local) {
    // Catch the local branch up with origin when it is only behind; a local
    // branch with commits origin lacks is kept as it is.
    if (remote && await ok(root, 'merge-base', '--is-ancestor', br, `origin/${br}`)) {
      await git(root, 'branch', '-f', br, `origin/${br}`)
    }
    await git(root, 'worktree', 'add', '--quiet', wt, br)
  } else if (remote) {
    await git(root, 'worktree', 'add', '--quiet', '-b', br, wt, `origin/${br}`)
  } else {
    await git(root, 'worktree', 'add', '--quiet', '--no-track', '-b', br, wt, `origin/${cfg.goal}`)
    reopened = false
  }
  const rec = {
    topic,
    title: title || prev?.title || topic,
    to: to ?? prev?.to ?? null,
    branch: br,
    config: cfg,
  }
  await mkdir(join(stateDir(root), 'topics'), { recursive: true })
  await writeFile(record(root, topic), JSON.stringify(rec, null, 2) + '\n')
  if (!reopened) await addChangesSections(wt, rec, log)
  return { ...rec, reopened }
}

// addChangesSections adds the topic's section to each book's Changes page:
// its id, its title, and an empty description to write.
async function addChangesSections (wt, { topic, title, config: cfg }, log) {
  for (const book of cfg.books) {
    if (!existsSync(join(wt, book, 'antora.yml'))) continue
    const page = changesPage(wt, book)
    if (!page) {
      log(`specboard: ${book} has no changes.adoc; skipping the Changes section for ${topic}`)
      continue
    }
    const text = await readFile(page, 'utf8')
    await writeFile(page, text.replace(/\n*$/, '\n\n') + `[#${topic}]\n== ${title}\n\n`)
  }
}

export async function read (root, topic) {
  try {
    return JSON.parse(await readFile(record(root, topic), 'utf8'))
  } catch {
    return null
  }
}

// configOf is the config the topic read from goal when it opened; the
// defaults for a topic recorded before there was one.
export async function configOf (root, topic) {
  return (await read(root, topic))?.config ?? config.DEFAULTS
}

// list is the open topics: those with a record and a worktree.
export async function list (root) {
  let names
  try {
    names = await readdir(join(stateDir(root), 'topics'))
  } catch {
    return []
  }
  const out = []
  for (const name of names.filter((n) => n.endsWith('.json')).sort()) {
    const rec = await read(root, name.slice(0, -5))
    if (rec && existsSync(worktree(root, rec.topic))) out.push(rec)
  }
  return out
}

// reopenAll adds back the worktree of each recorded topic that lost it
// (a fresh clone of the workspace, or a removed .specboard/worktrees/).
export async function reopenAll (root, opts) {
  let names
  try {
    names = await readdir(join(stateDir(root), 'topics'))
  } catch {
    return
  }
  for (const name of names.filter((n) => n.endsWith('.json'))) {
    const rec = await read(root, name.slice(0, -5))
    if (rec && !existsSync(worktree(root, rec.topic))) {
      if (await ok(root, 'rev-parse', '--verify', '--quiet', `refs/heads/${rec.branch}`)) {
        await git(root, 'worktree', 'prune')
        await open(root, rec, opts)
      } else {
        await rm(record(root, rec.topic), { force: true })
      }
    }
  }
}

// close removes the topic's worktree and keeps its branch. A worktree with
// uncommitted edits stays unless force is set.
export async function close (root, topic, { force = false } = {}) {
  const wt = worktree(root, topic)
  if (!existsSync(wt)) throw new Error(`topic ${topic} is not open`)
  if (!force && (await git(wt, 'status', '--porcelain')) !== '') {
    const err = new Error(`topic ${topic} has edits not committed yet`)
    err.code = 'DIRTY'
    throw err
  }
  await git(root, 'worktree', 'remove', '--force', wt)
  await rm(record(root, topic), { force: true })
}

// conversation is where a topic posts: its own `to`, or the server's.
export async function conversation (root, topic) {
  const rec = await read(root, topic)
  if (rec?.to) return rec.to
  try {
    return JSON.parse(await readFile(join(stateDir(root), 'server.json'), 'utf8')).to
  } catch {
    return null
  }
}
