// Requests: the whiteboard works on one request per branch, its
// request_branch (specboard.yml's; manual/request-<id> by default), in a git
// worktree under .specboard/worktrees/<id>/ (manual-specboard.md,
// "Requests"). A request is metafore/requests/<id>/ (metafore-requests.md):
// its request.yml holds its title and changelog line. A request's record
// (its branch, and the config it read from main when it opened) is
// .specboard/requests/<id>.json, so `just specboard new` and `open` work with
// or without a running server, and the server lists requests from disk.
import { existsSync } from 'node:fs'
import { mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import { parse } from 'yaml'
import { git, ok } from './git.js'
import * as config from './config.js'
import { bookbuild } from './render.js'

// ID is a request's id: its parent issue, such as COV-700.
export const ID = /^[A-Za-z0-9_-]+$/

export const stateDir = (root) => join(root, '.specboard')
export const worktree = (root, id) => join(stateDir(root), 'worktrees', id)
export const dirOf = (id) => `${config.REQUESTS}/${id}`
export const ymlOf = (id) => `${dirOf(id)}/request.yml`
const record = (root, id) => join(stateDir(root), 'requests', `${id}.json`)

const checkId = (id) => {
  if (!ID.test(id || '')) throw new Error(`request id ${JSON.stringify(id)}: use [A-Za-z0-9_-]+, such as COV-700`)
}

// newRequest is the text of a request.yml with a title, a changelog line,
// and no slots (metafore-requests.md, "request.yml"), as the request writer
// (the book build's requests/edit.js) writes it.
export async function newRequest ({ title, changelog }) {
  return (await bookbuild()).edit.newRequest({ title, changelog })
}

// fetchMain fetches origin's main, as the root's specboard.yml names it, and
// returns the config on it (each request reads its config from main).
async function fetchMain (root) {
  const { main } = await config.load(root)
  await git(root, 'fetch', '--quiet', 'origin', main)
  const cfg = await config.atMain(root, main)
  if (cfg.main !== main) await git(root, 'fetch', '--quiet', 'origin', cfg.main)
  return cfg
}

// onMain says whether the request is on origin's main.
const onMain = async (root, cfg, id) =>
  (await git(root, 'ls-tree', '--name-only', `refs/remotes/origin/${cfg.main}`, '--', ymlOf(id))) !== ''

const remoteHas = async (root, br) => (await git(root, 'ls-remote', '--heads', 'origin', br)) !== ''
const localHas = (root, br) => ok(root, 'rev-parse', '--verify', '--quiet', `refs/heads/${br}`)

async function save (root, rec) {
  await mkdir(join(stateDir(root), 'requests'), { recursive: true })
  await writeFile(record(root, rec.id), JSON.stringify(rec, null, 2) + '\n')
}

// create starts a request: a new branch from origin's main in a new
// worktree, with metafore/requests/<id>/request.yml holding the title, the
// changelog line and no slots. It refuses an id that is already a request,
// on main or on a branch.
export async function create (root, { id, title, changelog }) {
  checkId(id)
  if (typeof title !== 'string' || !title.trim()) throw new Error('a new request needs a title')
  if (typeof changelog !== 'string' || !changelog.trim() || changelog.trim().includes('\n')) throw new Error('a new request needs a changelog line, on one line')
  const wt = worktree(root, id)
  if (existsSync(wt)) throw new Error(`request ${id} is already open`)
  // Forget worktrees whose directory was deleted by hand, so git lets this
  // one be added again.
  await git(root, 'worktree', 'prune')
  const cfg = await fetchMain(root)
  const br = config.branchOf(cfg, id)
  if (await onMain(root, cfg, id)) throw new Error(`${id} is already a request, on ${cfg.main}: open it`)
  if (await localHas(root, br) || await remoteHas(root, br)) throw new Error(`${id} is already a request, on ${br}: open it`)
  const yml = await newRequest({ title: title.trim(), changelog: changelog.trim() })
  await mkdir(join(stateDir(root), 'worktrees'), { recursive: true })
  await git(root, 'worktree', 'add', '--quiet', '--no-track', '-b', br, wt, `origin/${cfg.main}`)
  await mkdir(join(wt, dirOf(id)), { recursive: true })
  await writeFile(join(wt, ymlOf(id)), yml)
  const rec = { id, branch: br, config: cfg }
  await save(root, rec)
  return { ...rec, created: true }
}

// open adds an existing request's worktree. A request whose branch exists
// opens from it: the local branch, caught up with origin when it is only
// behind, or else origin's. A request on main with no branch opens on a new
// branch from origin's main. Then it merges origin's main into the branch;
// when that conflicts, it opens nothing and names the files to merge by hand.
export async function open (root, id) {
  checkId(id)
  const wt = worktree(root, id)
  if (existsSync(wt)) throw new Error(`request ${id} is already open`)
  await git(root, 'worktree', 'prune')
  const cfg = await fetchMain(root)
  const br = (await read(root, id))?.branch ?? config.branchOf(cfg, id)
  const remote = await remoteHas(root, br)
  if (remote) await git(root, 'fetch', '--quiet', 'origin', `+refs/heads/${br}:refs/remotes/origin/${br}`)
  const local = await localHas(root, br)
  await mkdir(join(stateDir(root), 'worktrees'), { recursive: true })
  if (local) {
    // A local branch with commits origin lacks is kept as it is.
    if (remote && await ok(root, 'merge-base', '--is-ancestor', br, `origin/${br}`)) {
      await git(root, 'branch', '-f', br, `origin/${br}`)
    }
    await git(root, 'worktree', 'add', '--quiet', wt, br)
  } else if (remote) {
    await git(root, 'worktree', 'add', '--quiet', '-b', br, wt, `origin/${br}`)
  } else if (await onMain(root, cfg, id)) {
    await git(root, 'worktree', 'add', '--quiet', '--no-track', '-b', br, wt, `origin/${cfg.main}`)
  } else {
    throw new Error(`no request ${id}: not on ${cfg.main}, nor on ${br}`)
  }
  try {
    await mergeMain(wt, id, cfg)
  } catch (err) {
    await git(root, 'worktree', 'remove', '--force', wt)
    throw err
  }
  const rec = { id, branch: br, config: cfg }
  await save(root, rec)
  return { ...rec, created: false }
}

// mergeMain merges origin's main into the worktree's branch; a conflict
// aborts the merge and throws, naming the files.
async function mergeMain (wt, id, cfg) {
  if (await ok(wt, 'merge-base', '--is-ancestor', `origin/${cfg.main}`, 'HEAD')) return
  if (await ok(wt, 'merge', '--quiet', '--no-verify', '--no-edit', '-m', `${id}: merge origin/${cfg.main}`, `origin/${cfg.main}`)) return
  const files = (await git(wt, 'diff', '--name-only', '--diff-filter=U')).split('\n').filter(Boolean)
  await ok(wt, 'merge', '--abort')
  throw new Error(`merging origin/${cfg.main} into ${config.branchOf(cfg, id)} conflicts in ${files.join(', ') || 'its files'}: merge them by hand`)
}

export async function read (root, id) {
  try {
    return JSON.parse(await readFile(record(root, id), 'utf8'))
  } catch {
    return null
  }
}

// configOf is the config the request read from main when it opened.
export async function configOf (root, id) {
  return (await read(root, id))?.config ?? config.DEFAULTS
}

// fields is a request's title and changelog line, as its request.yml in
// the worktree has them ('' when it can't be read).
export async function fields (root, id) {
  try {
    const yml = parse(await readFile(join(worktree(root, id), ymlOf(id)), 'utf8'))
    return { title: typeof yml?.title === 'string' ? yml.title : '', changelog: typeof yml?.changelog === 'string' ? yml.changelog : '' }
  } catch {
    return { title: '', changelog: '' }
  }
}

// list is the open requests: those with a record and a worktree, with
// their title and changelog line.
export async function list (root) {
  const out = []
  for (const id of await recorded(root)) {
    const rec = await read(root, id)
    if (rec && existsSync(worktree(root, id))) out.push({ ...rec, ...await fields(root, id) })
  }
  return out
}

async function recorded (root) {
  try {
    return (await readdir(join(stateDir(root), 'requests'))).filter((n) => n.endsWith('.json')).map((n) => n.slice(0, -5)).sort()
  } catch {
    return []
  }
}

// available is what Open lists: the requests on origin's main and the ids of
// the request branches on origin, each {id, main, branch, open}. Without
// origin, it lists what the last fetch saw.
export async function available (root) {
  const cfg = await fetchMain(root).catch(async () => config.load(root))
  const ids = new Map()
  const add = (id, key) => ids.set(id, { id, main: false, branch: false, open: false, ...ids.get(id), [key]: true })
  const listed = await git(root, 'ls-tree', '-d', '--name-only', `refs/remotes/origin/${cfg.main}`, `${config.REQUESTS}/`).catch(() => '')
  for (const p of listed.split('\n').filter(Boolean)) add(p.slice(config.REQUESTS.length + 1), 'main')
  const [pre, post] = cfg.request_branch.split('{id}')
  const heads = await git(root, 'ls-remote', '--heads', 'origin', `refs/heads/${pre}*`).catch(() => '')
  for (const line of heads.split('\n')) {
    const ref = line.split('\t')[1]?.slice('refs/heads/'.length)
    if (!ref?.startsWith(pre) || !ref.endsWith(post)) continue
    const id = ref.slice(pre.length, ref.length - post.length)
    if (ID.test(id) && config.branchOf(cfg, id) === ref) add(id, 'branch')
  }
  for (const id of await recorded(root)) if (ids.has(id) && existsSync(worktree(root, id))) ids.get(id).open = true
  return [...ids.values()].sort((a, b) => a.id.localeCompare(b.id))
}

// reopenAll adds back the worktree of each recorded request that lost it
// (a fresh clone of the workspace, or a removed .specboard/worktrees/). One
// that can't open, its merge with main conflicting say, is logged and stays
// recorded for the next start.
export async function reopenAll (root, { log = console.warn } = {}) {
  for (const id of await recorded(root)) {
    const rec = await read(root, id)
    if (!rec || existsSync(worktree(root, id))) continue
    if (!(await localHas(root, rec.branch)) && !(await remoteHas(root, rec.branch).catch(() => false))) {
      await rm(record(root, id), { force: true })
      continue
    }
    await open(root, id).catch((err) => log(`specboard: reopening ${id}: ${err.message}`))
  }
}

// close removes the request's worktree and keeps its branch. A worktree
// with uncommitted edits stays unless force is set.
export async function close (root, id, { force = false } = {}) {
  const wt = worktree(root, id)
  if (!existsSync(wt)) throw new Error(`request ${id} is not open`)
  if (!force && (await git(wt, 'status', '--porcelain')) !== '') {
    const err = new Error(`request ${id} has edits not committed yet`)
    err.code = 'DIRTY'
    throw err
  }
  await git(root, 'worktree', 'remove', '--force', wt)
  await rm(record(root, id), { force: true })
}
