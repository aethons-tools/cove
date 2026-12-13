// config.js: protophor.yml at the root of a repository, which tells the
// tools what they can't find in metafore/ (protophor-plugin.md,
// "protophor.yml"): its branches, its site, and Check's checks. Every key
// has a default, so a repository that takes the defaults needs no file; an
// unknown key is an error. The books are the folders under metafore/books/
// that hold a book.yml, and the requests the folders under
// metafore/requests/: the request tooling reads them there, so they aren't
// settings.
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import path from 'node:path'
import { parse } from 'yaml'

export const FILE = 'protophor.yml'
// The file protophor.yml replaces, which a repository that still has one
// learns is gone.
export const RETIRED_FILE = 'specboard.yml'

// DEFAULTS is the config with no file. site.title is null here: named()
// makes it the repository's name.
export const DEFAULTS = Object.freeze({
  main: 'main',
  release: 'release',
  request_branch: 'manual/request-{id}',
  site: Object.freeze({ title: null, customer: null }),
  checks: Object.freeze({ vale: null, audit: null }),
})

const KEYS = ['main', 'release', 'request_branch', 'site', 'checks']
// The keys of the spec board before requests, which a file that still sets
// one learns are gone.
const RETIRED = ['books', 'playbook', 'goal', 'topic_branch']
const DIR = /^(?!\/)(?!.*(^|\/)\.\.?(\/|$))[^\s\\]+$/
const BOOK = /^(?!\.\.?$)[^\s\\/]+$/
const BRANCH = /^(?!-)(?!.*\.\.)[A-Za-z0-9._/{}-]+$/

const isString = (v) => typeof v === 'string' && v !== ''
const isMapping = (v) => v != null && typeof v === 'object' && !Array.isArray(v)
// only throws on a key of m that isn't one of keys, named by where.
const only = (m, keys, where, bad) => {
  for (const k of Object.keys(m)) if (!keys.includes(k)) throw bad(`${where}unknown key ${k} (the keys are ${keys.join(', ')})`)
}

// parseConfig is the config a protophor.yml text gives: the file's values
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
  if (!isMapping(doc)) throw bad('not a mapping of keys to values')
  for (const k of Object.keys(doc)) {
    if (RETIRED.includes(k)) throw bad(`${k}: the spec board no longer reads it: it works on requests, on ${DEFAULTS.main} (the keys are ${KEYS.join(', ')})`)
  }
  only(doc, KEYS, '', bad)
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
  if ('site' in doc) cfg.site = site(doc.site, bad)
  if ('checks' in doc) cfg.checks = checks(doc.checks, bad)
  return cfg
}

// site is protophor.yml's site: the team site's title, and the customer
// site, which there is none of when customer is omitted.
function site (s, bad) {
  const out = { title: null, customer: null }
  if (s == null) return out
  if (!isMapping(s)) throw bad('site: a mapping with title and customer')
  only(s, ['title', 'customer'], 'site: ', bad)
  if (s.title != null) {
    if (!isString(s.title)) throw bad('site.title: the team site\'s title')
    out.title = s.title
  }
  if (s.customer != null) {
    const c = s.customer
    if (!isMapping(c)) throw bad('site.customer: a mapping with book, base and back')
    only(c, ['book', 'base', 'back'], 'site.customer: ', bad)
    if (!isString(c.book) || !BOOK.test(c.book)) throw bad('site.customer.book: a book\'s folder in metafore/books/')
    if (c.base != null && !(isString(c.base) && c.base.startsWith('/') && !/\s/.test(c.base))) throw bad('site.customer.base: a path, such as /manual/')
    let back = null
    if (c.back != null) {
      if (!isMapping(c.back)) throw bad('site.customer.back: a mapping with text and href')
      only(c.back, ['text', 'href'], 'site.customer.back: ', bad)
      if (!isString(c.back.text) || !isString(c.back.href)) throw bad('site.customer.back: a link\'s text and its href')
      back = { text: c.back.text, href: c.back.href }
    }
    out.customer = { book: c.book, base: (c.base ?? '/').replace(/\/*$/, '/'), back }
  }
  return out
}

function checks (c, bad) {
  if (c == null) return { vale: null, audit: null }
  if (!isMapping(c)) throw bad('checks: a mapping with vale and audit')
  only(c, ['vale', 'audit'], 'checks: ', bad)
  const out = { vale: null, audit: null }
  if (c.vale != null && c.vale !== '') {
    if (!isString(c.vale)) throw bad('checks.vale: a command')
    out.vale = c.vale
  }
  if (c.audit != null) {
    const a = c.audit
    if (!isMapping(a)) throw bad('checks.audit: a mapping with path, exclude and repo_url')
    only(a, ['path', 'exclude', 'repo_url'], 'checks.audit: ', bad)
    if (!isString(a.path) || !DIR.test(a.path)) throw bad('checks.audit.path: a folder in the repository')
    const exclude = a.exclude ?? []
    if (!Array.isArray(exclude) || !exclude.every(isString)) throw bad('checks.audit.exclude: a list of patterns')
    if (a.repo_url != null && !isString(a.repo_url)) throw bad('checks.audit.repo_url: a URL')
    out.audit = { path: a.path.replace(/\/+$/, ''), exclude, repo_url: a.repo_url ?? null }
  }
  return out
}

// named is cfg with its site's title, the repository's name by default.
export function named (cfg, root) {
  cfg.site.title ??= repoName(root)
  return cfg
}

// repoName is the name of the repository at root: the last part of its
// origin's URL, without .git, so not the checkout's folder (a Jam studio's
// is workspace); root's folder's name when it has no origin.
export function repoName (root) {
  let url = ''
  try {
    url = execFileSync('git', ['-C', root, 'remote', 'get-url', 'origin'], { stdio: ['ignore', 'pipe', 'ignore'] }).toString('utf8').trim()
  } catch {}
  return url.replace(/\/+$/, '').replace(/\.git$/, '').split(/[/:]/).pop() || path.basename(path.resolve(root))
}

// retired is the error for a repository whose specboard.yml has no
// protophor.yml beside it, at where, so its settings aren't lost.
export const retired = (where = '') => new Error(`${RETIRED_FILE}${where}: protophor.yml replaces it: rename it ${FILE}`)

// load is the config in the working tree at root, or the defaults without
// a protophor.yml; a specboard.yml without one is an error, so its settings
// aren't lost.
export function load (root) {
  let text = null
  try {
    text = fs.readFileSync(path.join(root, FILE), 'utf8')
  } catch (err) {
    if (err.code !== 'ENOENT') throw err
    if (fs.existsSync(path.join(root, RETIRED_FILE))) throw retired()
  }
  return named(parseConfig(text), root)
}
