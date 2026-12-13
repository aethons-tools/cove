// Config: specboard.yml at the root of the repository the whiteboard runs
// in, the interface between the whiteboard and a docs repository
// (specboard-skill.md, "specboard.yml"): its branches and Check's checks.
// Every key has a default, and the defaults are cove's layout, so cove needs
// no file. The books are the folders under metafore/books/ that hold a
// book.yml, and the requests the folders under metafore/requests/: the
// request tooling reads them there, so they aren't settings.
//
// A request takes its config from main when it opens (requests.js keeps it
// in the request's record), so a request that changes specboard.yml changes
// it for later requests only. The branch that is main comes from the file in
// the root's own checkout.
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { parse } from 'yaml'
import { git } from './git.js'

export const FILE = 'specboard.yml'
// Where the books and the requests are, as the request tooling has them
// (manual/bookbuild/requests/model.js).
export const BOOKS = 'metafore/books'
export const REQUESTS = 'metafore/requests'
// CHECK_DIR starts the name of the folder Check writes a request's pages
// to, in their book, for Vale (check.js); UNCHECKED is a pathspec for git
// that leaves those folders out, so a checkpoint never commits one.
export const CHECK_DIR = '.specboard-check-'
export const UNCHECKED = `:(exclude,glob)**/${CHECK_DIR}*/**`

export const DEFAULTS = Object.freeze({
  main: 'main',
  release: 'release',
  request_branch: 'manual/request-{id}',
  checks: Object.freeze({ vale: 'scripts/vale.sh', audit: null }),
})

const KEYS = ['main', 'release', 'request_branch', 'checks']
// The keys of the whiteboard before requests, which a file that still sets
// one learns are gone.
const RETIRED = ['books', 'playbook', 'goal', 'topic_branch']
const DIR = /^(?!\/)(?!.*(^|\/)\.\.?(\/|$))[^\s\\]+$/
const BRANCH = /^(?!-)(?!.*\.\.)[A-Za-z0-9._/{}-]+$/

const isString = (v) => typeof v === 'string' && v !== ''

// parseConfig is the config a specboard.yml text gives: the file's values
// over the defaults. A key the file omits keeps its default, except inside
// checks, where a file that sets checks runs only the checks it names; a
// vale of "" skips Vale. Unknown keys, retired ones included, and values of
// the wrong kind are errors, named by `from`.
export function parseConfig (text, from = FILE) {
  const bad = (what) => new Error(`${from}: ${what}`)
  let doc = null
  try {
    if (text != null) doc = parse(text)
  } catch (err) {
    throw bad(`not YAML: ${err.message}`)
  }
  const cfg = structuredClone(DEFAULTS)
  if (doc == null) return cfg
  if (typeof doc !== 'object' || Array.isArray(doc)) throw bad('not a mapping of keys to values')
  for (const k of Object.keys(doc)) {
    if (RETIRED.includes(k)) throw bad(`${k}: the whiteboard no longer reads it: it works on requests, on ${DEFAULTS.main} (the keys are ${KEYS.join(', ')})`)
    if (!KEYS.includes(k)) throw bad(`unknown key ${k} (the keys are ${KEYS.join(', ')})`)
  }
  for (const k of ['main', 'release']) {
    if (k in doc) {
      if (!isString(doc[k]) || !BRANCH.test(doc[k]) || doc[k].includes('{')) throw bad(`${k}: a branch name`)
      cfg[k] = doc[k]
    }
  }
  if ('request_branch' in doc) {
    const t = doc.request_branch
    if (!isString(t) || !BRANCH.test(t) || !t.includes('{id}') || t.replaceAll('{id}', '').includes('{')) throw bad('request_branch: a branch name with {id} in it')
    cfg.request_branch = t
  }
  if ('checks' in doc) cfg.checks = checks(doc.checks, bad)
  return cfg
}

function checks (c, bad) {
  if (c == null) return { vale: null, audit: null }
  if (typeof c !== 'object' || Array.isArray(c)) throw bad('checks: a mapping with vale and audit')
  for (const k of Object.keys(c)) if (!['vale', 'audit'].includes(k)) throw bad(`checks: unknown key ${k} (the keys are vale, audit)`)
  const out = { vale: null, audit: null }
  if (c.vale != null && c.vale !== '') {
    if (!isString(c.vale)) throw bad('checks.vale: a command')
    out.vale = c.vale
  }
  if (c.audit != null) {
    const a = c.audit
    if (typeof a !== 'object' || Array.isArray(a)) throw bad('checks.audit: a mapping with path, exclude and repo_url')
    for (const k of Object.keys(a)) if (!['path', 'exclude', 'repo_url'].includes(k)) throw bad(`checks.audit: unknown key ${k} (the keys are path, exclude, repo_url)`)
    if (!isString(a.path) || !DIR.test(a.path)) throw bad('checks.audit.path: a folder in the repository')
    const exclude = a.exclude ?? []
    if (!Array.isArray(exclude) || !exclude.every(isString)) throw bad('checks.audit.exclude: a list of patterns')
    if (a.repo_url != null && !isString(a.repo_url)) throw bad('checks.audit.repo_url: a URL')
    out.audit = { path: a.path.replace(/\/+$/, ''), exclude, repo_url: a.repo_url ?? null }
  }
  return out
}

// load is the config in the root's checkout, or the defaults without one.
export async function load (root) {
  let text = null
  try {
    text = await readFile(join(root, FILE), 'utf8')
  } catch (err) {
    if (err.code !== 'ENOENT') throw err
  }
  return parseConfig(text)
}

// atMain is the config on origin's main branch (fetched), or the defaults
// when main has no specboard.yml.
export async function atMain (root, main) {
  const ref = `refs/remotes/origin/${main}`
  let text = null
  try {
    if ((await git(root, 'ls-tree', '--name-only', ref, '--', FILE)) !== '') text = await git(root, 'show', `${ref}:${FILE}`)
  } catch (err) {
    throw new Error(`reading ${FILE} from origin/${main}: ${err.message}`)
  }
  return parseConfig(text, `${FILE} on ${main}`)
}

// branchOf is a request's branch: request_branch with its id.
export const branchOf = (cfg, id) => cfg.request_branch.replaceAll('{id}', id)
