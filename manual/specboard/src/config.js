// Config: specboard.yml at the root of the repository the whiteboard runs
// in, which names its books, branches and checks
// (docs/modules/ROOT/pages/specboard-skill.adoc). Every key has a default,
// and the defaults are cove's layout, so cove needs no file. The layout is
// what the tree holds: Markdown books in manual/book/ and docs/ (a book.yml),
// or, until they are converted, AsciiDoc books in manual/ and docs/ with
// manual/'s playbook (DEFAULTS); the audit's defaults exclude the Changes page
// and the navs of a Markdown docs/ book.
//
// A topic takes its config from goal when it opens (topics.js keeps it in
// the topic's record), so a topic that changes specboard.yml changes it for
// later topics only. The branch that is goal comes from the file in the
// root's own checkout.
import { existsSync } from 'node:fs'
import { readFile } from 'node:fs/promises'
import { join } from 'node:path'
import { parse } from 'yaml'
import { git } from './git.js'

export const FILE = 'specboard.yml'

export const DEFAULTS = Object.freeze({
  books: ['manual', 'docs'],
  playbook: 'manual/antora-playbook.yml',
  goal: 'goal',
  main: 'main',
  release: 'release',
  topic_branch: 'manual/goal-{topic}',
  checks: {
    vale: 'scripts/vale.sh',
    audit: {
      path: 'docs',
      exclude: ['superpowers/*', 'modules/ROOT/pages/changes.adoc'],
      repo_url: 'https://github.com/aethons-tools/cove/blob/main',
    },
  },
})

// The defaults where manual/book/ and docs/ are Markdown books.
const MARKDOWN = { books: ['manual/book', 'docs'], playbook: null }
const MARKDOWN_EXCLUDE = ['superpowers/*', 'nav.md', 'changes.md']

// defaultsOf is cove's layout as a tree holds it: has(path) says whether the
// tree has the file.
export async function defaultsOf (has) {
  const cfg = structuredClone(DEFAULTS)
  if (await has('manual/book/book.yml')) Object.assign(cfg, MARKDOWN)
  if (await has(`${cfg.checks.audit.path}/book.yml`)) cfg.checks.audit.exclude = [...MARKDOWN_EXCLUDE]
  return cfg
}

const KEYS = ['books', 'playbook', 'goal', 'main', 'release', 'topic_branch', 'checks']
const DIR = /^(?!\/)(?!.*(^|\/)\.\.?(\/|$))[^\s\\]+$/
const BRANCH = /^(?!-)(?!.*\.\.)[A-Za-z0-9._/{}-]+$/

const isString = (v) => typeof v === 'string' && v !== ''

// parseConfig is the config a specboard.yml text gives: the file's values
// over the defaults (defaultsOf's for the tree, DEFAULTS without). A key the
// file omits keeps its default, except inside checks, where a file that sets
// checks runs only the checks it names. An empty playbook is none: it is for
// AsciiDoc books only. Unknown keys, values of the wrong kind and a book in
// another book are errors, named by `from`.
export function parseConfig (text, from = FILE, defaults = DEFAULTS) {
  const bad = (what) => new Error(`${from}: ${what}`)
  let doc = null
  try {
    if (text != null) doc = parse(text)
  } catch (err) {
    throw bad(`not YAML: ${err.message}`)
  }
  if (doc == null) return structuredClone(defaults)
  if (typeof doc !== 'object' || Array.isArray(doc)) throw bad('not a mapping of keys to values')
  for (const k of Object.keys(doc)) if (!KEYS.includes(k)) throw bad(`unknown key ${k} (the keys are ${KEYS.join(', ')})`)
  const cfg = structuredClone(defaults)
  if ('books' in doc) {
    const books = doc.books
    if (!Array.isArray(books) || !books.length || !books.every((b) => isString(b) && DIR.test(b))) throw bad('books: a list of folders in the repository')
    cfg.books = books.map((b) => b.replace(/\/+$/, ''))
    // A file is in one book: bookOf and books.js take the first that holds it.
    for (const b of cfg.books) {
      const outer = cfg.books.find((o) => o !== b && (b + '/').startsWith(o + '/'))
      if (outer) throw bad(`books: ${b} is in ${outer}; a book can't be in another`)
    }
    if (new Set(cfg.books).size !== cfg.books.length) throw bad('books: a book is listed twice')
  }
  if ('playbook' in doc) {
    if (doc.playbook != null && (!isString(doc.playbook) || !DIR.test(doc.playbook))) throw bad('playbook: a path in the repository')
    cfg.playbook = doc.playbook ?? null
  }
  for (const k of ['goal', 'main', 'release']) {
    if (k in doc) {
      if (!isString(doc[k]) || !BRANCH.test(doc[k]) || doc[k].includes('{')) throw bad(`${k}: a branch name`)
      cfg[k] = doc[k]
    }
  }
  if ('topic_branch' in doc) {
    const t = doc.topic_branch
    if (!isString(t) || !BRANCH.test(t) || !t.includes('{topic}') || t.replaceAll('{topic}', '').includes('{')) throw bad('topic_branch: a branch name with {topic} in it')
    cfg.topic_branch = t
  }
  if ('checks' in doc) cfg.checks = checks(doc.checks, bad)
  return cfg
}

function checks (c, bad) {
  if (c == null) return { vale: null, audit: null }
  if (typeof c !== 'object' || Array.isArray(c)) throw bad('checks: a mapping with vale and audit')
  for (const k of Object.keys(c)) if (!['vale', 'audit'].includes(k)) throw bad(`checks: unknown key ${k} (the keys are vale, audit)`)
  const out = { vale: null, audit: null }
  if (c.vale != null) {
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
  return parseConfig(text, FILE, await defaultsOf((p) => existsSync(join(root, p))))
}

// atGoal is the config on origin's goal branch (fetched), or the defaults
// when goal has no specboard.yml.
export async function atGoal (root, goal) {
  const ref = `refs/remotes/origin/${goal}`
  let text = null
  let defaults
  try {
    const has = async (p) => (await git(root, 'ls-tree', '--name-only', ref, '--', p)) !== ''
    if (await has(FILE)) text = await git(root, 'show', `${ref}:${FILE}`)
    defaults = await defaultsOf(has)
  } catch (err) {
    throw new Error(`reading ${FILE} from origin/${goal}: ${err.message}`)
  }
  return parseConfig(text, `${FILE} on ${goal}`, defaults)
}

// bookOf is the book a worktree-relative path is in, or null.
export function bookOf (cfg, file) {
  return cfg.books.find((b) => file.startsWith(b + '/')) ?? null
}

const escape = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

// pagePattern matches, by worktree-relative path, the books' pages; with
// kind 'changes', each book's Changes page (in ROOT); with kind 'module',
// any AsciiDoc file in a book's modules (a nav.adoc too).
export function pagePattern (cfg, kind = 'page') {
  const books = cfg.books.map(escape).join('|')
  const rest = { page: '[^/]+/pages/.+\\.adoc', changes: 'ROOT/pages/changes\\.adoc', module: '.*\\.adoc' }[kind]
  return new RegExp(`^(${books})/modules/${rest}$`)
}
