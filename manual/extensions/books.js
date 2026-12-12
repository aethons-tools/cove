// Antora extension: books from local git clones (metafore/books/architecture/manual-books.md).
// A content source fails the build on a branch without its `start_path`, so a
// book some branches don't have yet (the architecture book, docs/ of this
// repo) is listed here instead of under content.sources. Its clone is `dir`
// (relative to the playbook): if there is no git clone there, the book is
// skipped with a warning.
// Antora reads each branch from the clone: the local branch of that name (the
// working tree if it is checked out), else origin's; and fails if that has no
// `start_path`. So a branch is kept only when the one Antora will read has it;
// one that doesn't exist is dropped quietly, one without the book with a
// warning, and a book with no branches left is skipped with a warning.
//
// Playbook (team playbooks only; never the customer one):
//   antora:
//     extensions:
//     - require: ./extensions/books.js
//       books:
//       - name: architecture       # the component name, from its antora.yml
//         dir: ..
//         start_path: docs
//         branches: [release, main, goal]
//         version: {release: released, main: next, goal: goal}
'use strict'

const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')

// git runs git in the clone and returns its trimmed output, or undefined when it fails.
function git (clone, ...args) {
  try {
    return execFileSync('git', ['-C', clone, ...args], { stdio: ['ignore', 'pipe', 'ignore'] }).toString().trim()
  } catch {}
}

// branchState says what Antora will find for `branch` in the clone: 'missing'
// (no local or origin branch: skipped), 'empty' (no startPath in it) or 'ok'.
function branchState (clone, branch, startPath) {
  const descriptor = `${startPath}/antora.yml`
  if (git(clone, 'symbolic-ref', '--short', '-q', 'HEAD') === branch) {
    return fs.existsSync(path.join(clone, descriptor)) ? 'ok' : 'empty'
  }
  for (const ref of [`refs/heads/${branch}`, `refs/remotes/origin/${branch}`]) {
    if (git(clone, 'rev-parse', '--verify', '-q', ref) === undefined) continue
    return git(clone, 'cat-file', '-e', `${ref}:${descriptor}`) === undefined ? 'empty' : 'ok'
  }
  return 'missing'
}

// bookSources resolves each book to a content source, or to a warning when its
// clone isn't there.
function bookSources (books = [], { playbookDir = '.' } = {}) {
  const sources = []
  const warnings = []
  for (const { name, dir, startPath, branches, version } of books) {
    const clone = path.resolve(playbookDir, dir || '')
    if (!fs.existsSync(path.join(clone, '.git'))) {
      warnings.push(`no clone at ${clone}; building without the ${name} book`)
      continue
    }
    const kept = []
    for (const b of branches) {
      const state = branchState(clone, b, startPath)
      if (state === 'ok') kept.push(b)
      else if (state === 'empty') warnings.push(`${b} in ${clone} has no ${startPath}/; the ${name} book skips it`)
    }
    if (!kept.length) {
      warnings.push(`no branch of ${clone} has ${startPath}/; building without the ${name} book`)
      continue
    }
    sources.push({ url: clone, startPath, branches: kept, ...(version && { version }) })
  }
  return { sources, warnings }
}

function register ({ config }) {
  const logger = this.getLogger('books')
  this.once('playbookBuilt', ({ playbook }) => {
    const { sources, warnings } = bookSources(config.books, { playbookDir: playbook.dir })
    warnings.forEach((w) => logger.warn(w))
    for (const s of sources) logger.info(`adding a book from ${s.url}`)
    playbook.content.sources.push(...sources)
  })
}

module.exports = { register, bookSources }
