import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { test } from 'node:test'
import { execFileSync } from 'node:child_process'
import { DEFAULTS, load, parseConfig, repoName } from '../config.js'

// repo is a folder named name holding files.
function repo (t, files = {}, name = 'books') {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'protophor-config-'))
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }))
  const root = path.join(tmp, name)
  fs.mkdirSync(root)
  for (const [f, text] of Object.entries(files)) fs.writeFileSync(path.join(root, f), text)
  return root
}

const NONE = {
  main: 'main',
  release: 'release',
  request_branch: 'manual/request-{id}',
  site: { title: null, customer: null },
  checks: { vale: null, audit: null },
}

test('with no protophor.yml, or an empty one, every key takes its default: no checks, no customer site', (t) => {
  assert.deepEqual(parseConfig(null), NONE)
  assert.deepEqual(parseConfig(''), NONE)
  assert.deepEqual(parseConfig('# nothing\n'), NONE)
  assert.deepEqual(DEFAULTS, NONE)
  // The team site's title is the repository's name: its folder's without an origin.
  assert.deepEqual(load(repo(t, {}, 'docs-repo')), { ...NONE, site: { title: 'docs-repo', customer: null } })
})

test('protophor.yml sets each key; a key it omits keeps its default', (t) => {
  assert.equal(parseConfig('main: trunk\n').main, 'trunk')
  assert.equal(parseConfig('release: shipped\n').release, 'shipped')
  assert.equal(parseConfig('request_branch: spec/{id}\n').request_branch, 'spec/{id}')
  assert.deepEqual({ ...parseConfig('main: trunk\n'), main: 'main' }, DEFAULTS)
  // site: the team site's title, and the customer site, with its base ("/"
  // by default, ending in /) and its link back (none by default).
  assert.deepEqual(parseConfig('site:\n  title: Jam books\n').site, { title: 'Jam books', customer: null })
  assert.deepEqual(parseConfig('site:\n  customer: {book: help}\n').site, { title: null, customer: { book: 'help', base: '/', back: null } })
  assert.deepEqual(parseConfig('site:\n  customer: {book: help, base: /app/manual, back: {text: Back to Jam, href: /app/}}\n').site.customer,
    { book: 'help', base: '/app/manual/', back: { text: 'Back to Jam', href: '/app/' } })
  assert.deepEqual(parseConfig('site: {}\n').site, { title: null, customer: null })
  assert.equal(load(repo(t, { 'protophor.yml': 'site: {title: Jam books}\n' })).site.title, 'Jam books')
  // checks names what Check runs: one it omits is skipped, and so is a vale of "".
  assert.deepEqual(parseConfig('checks:\n  vale: bin/lint --strict\n').checks, { vale: 'bin/lint --strict', audit: null })
  assert.deepEqual(parseConfig('checks:\n  vale: ""\n').checks, { vale: null, audit: null })
  assert.deepEqual(parseConfig('checks:\n  audit:\n    path: site/\n').checks, { vale: null, audit: { path: 'site', exclude: [], repo_url: null } })
  const audit = parseConfig('checks:\n  audit: {path: metafore/books/architecture, exclude: [nav.md], repo_url: https://x.test/blob/main}\n').checks.audit
  assert.deepEqual(audit, { path: 'metafore/books/architecture', exclude: ['nav.md'], repo_url: 'https://x.test/blob/main' })
  assert.deepEqual(parseConfig('checks: {}\n').checks, { vale: null, audit: null })
  assert.deepEqual(parseConfig('checks:\n').checks, { vale: null, audit: null })
})

test('protophor.yml refuses unknown keys, the keys it no longer reads, and values of the wrong kind', () => {
  for (const [text, err] of [
    ['- a\n', /not a mapping/],
    ['branch: x\n', /unknown key branch \(the keys are main, release, request_branch, site, checks\)/],
    ['books: [manual, docs]\n', /books: the spec board no longer reads it/],
    ['playbook: manual/antora-playbook.yml\n', /playbook: the spec board no longer reads it/],
    ['goal: goal\n', /goal: the spec board no longer reads it/],
    ['topic_branch: manual/goal-{topic}\n', /topic_branch: the spec board no longer reads it/],
    ['main: -x\n', /main: a branch/],
    ['main: [x]\n', /main: a branch/],
    ['release: a..b\n', /release: a branch/],
    ['request_branch: spec/board\n', /\{id\}/],
    ['request_branch: spec/{id}/{x}\n', /\{id\}/],
    ['site: [x]\n', /site: a mapping/],
    ['site: {name: x}\n', /site: unknown key name \(the keys are title, customer\)/],
    ['site: {title: [x]}\n', /site\.title/],
    ['site: {customer: help}\n', /site\.customer: a mapping/],
    ['site: {customer: {base: /m/}}\n', /site\.customer\.book/],
    ['site: {customer: {book: a/b}}\n', /site\.customer\.book/],
    ['site: {customer: {book: help, title: x}}\n', /site\.customer: unknown key title \(the keys are book, base, back\)/],
    ['site: {customer: {book: help, base: manual}}\n', /site\.customer\.base: a path/],
    ['site: {customer: {book: help, back: /app/}}\n', /site\.customer\.back: a mapping/],
    ['site: {customer: {book: help, back: {text: Back}}}\n', /site\.customer\.back: a link's text and its href/],
    ['site: {customer: {book: help, back: {text: Back, href: /, title: x}}}\n', /site\.customer\.back: unknown key title/],
    ['checks: [vale]\n', /checks: a mapping/],
    ['checks: {lint: x}\n', /checks: unknown key lint \(the keys are vale, audit\)/],
    ['checks: {vale: 3}\n', /checks\.vale: a command/],
    ['checks: {audit: {exclude: [a]}}\n', /checks\.audit\.path/],
    ['checks: {audit: {path: d, exclude: a}}\n', /checks\.audit\.exclude/],
    ['checks: {audit: {path: d, skip: a}}\n', /unknown key skip/],
  ]) {
    assert.throws(() => parseConfig(text), err, text)
  }
  assert.throws(() => parseConfig('nope: 1\n', 'protophor.yml on main'), /^Error: protophor\.yml on main: unknown key nope/)
  assert.throws(() => parseConfig('main: [a\n', 'protophor.yml on main'), /^Error: protophor\.yml on main: not YAML: /)
})

test('a repository that still has a specboard.yml, and no protophor.yml, is told to rename it', (t) => {
  assert.throws(() => load(repo(t, { 'specboard.yml': 'main: trunk\n' })), /specboard\.yml: protophor\.yml replaces it/)
  assert.equal(load(repo(t, { 'specboard.yml': 'main: trunk\n', 'protophor.yml': 'main: next\n' })).main, 'next')
})

test('the repository\'s name is its origin\'s, not the checkout\'s folder\'s', (t) => {
  for (const [url, name] of [
    ['https://github.com/aethons-tools/protophor.git', 'protophor'],
    ['https://github.com/aethons-tools/protophor', 'protophor'],
    ['git@github.com:aethons-tools/protophor.git', 'protophor'],
    ['/srv/git/books.git/', 'books'],
  ]) {
    const root = repo(t, {}, 'workspace')
    execFileSync('git', ['-C', root, 'init', '--quiet'])
    execFileSync('git', ['-C', root, 'remote', 'add', 'origin', url])
    assert.equal(repoName(root), name, url)
    assert.equal(load(root).site.title, name, url)
  }
  assert.equal(repoName(repo(t, {}, 'p3')), 'p3')
})
