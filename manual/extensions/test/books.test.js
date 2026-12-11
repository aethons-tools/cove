// books.js: which books a team build adds from local clones, and which of
// their branches. Hermetic: builds throwaway git repos in a temp dir.
'use strict'

const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { test } = require('node:test')
const { bookSources } = require('../books')

const book = {
  name: 'architecture',
  dir: 'book',
  startPath: 'docs',
  branches: ['main', 'goal'],
  version: { main: 'next', goal: 'goal' },
}

function git (dir, ...args) {
  execFileSync('git', ['-C', dir, '-c', 'user.name=t', '-c', 'user.email=t@t', ...args], { stdio: 'ignore' })
}

// repo makes a clone at <tmp>/book with `main` checked out holding
// metafore/books/architecture/book.yml (when withBook), and returns <tmp>.
function repo (withBook = true) {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'manual-books-'))
  const dir = path.join(tmp, 'book')
  fs.mkdirSync(path.join(dir, 'docs'), { recursive: true })
  git(dir, 'init', '-q', '-b', 'main')
  fs.writeFileSync(path.join(dir, withBook ? 'metafore/books/architecture/book.yml' : 'README'), 'name: architecture\n')
  git(dir, 'add', '-A')
  git(dir, 'commit', '-q', '-m', 'init')
  return tmp
}

test('no clone at dir: skipped with a warning', () => {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'manual-books-'))
  const { sources, warnings } = bookSources([book], { playbookDir: tmp })
  assert.deepEqual(sources, [])
  assert.match(warnings.join('\n'), /no clone at .*book; building without the architecture book/)
})

test('a clone at dir: its existing branches with the book', () => {
  const tmp = repo()
  const { sources, warnings } = bookSources([book], { playbookDir: tmp })
  assert.deepEqual(warnings, [])
  assert.deepEqual(sources, [
    { url: path.join(tmp, 'book'), startPath: 'docs', branches: ['main'], version: book.version },
  ])
})

test('origin branches count', () => {
  const tmp = repo()
  git(path.join(tmp, 'book'), 'update-ref', 'refs/remotes/origin/goal', 'HEAD')
  const { sources } = bookSources([book], { playbookDir: tmp })
  assert.deepEqual(sources[0].branches, ['main', 'goal'])
})

test('a branch without the book is dropped; none left skips the book', () => {
  const tmp = repo(false)
  const { sources, warnings } = bookSources([book], { playbookDir: tmp })
  assert.deepEqual(sources, [])
  assert.match(warnings.join('\n'), /main in .* has no docs\//)
  assert.match(warnings.join('\n'), /no branch of .* has docs\/; building without the architecture book/)
})

test('a local branch wins over origin: checked against the local one', () => {
  const tmp = repo()
  const dir = path.join(tmp, 'book')
  git(dir, 'update-ref', 'refs/remotes/origin/goal', 'HEAD')
  git(dir, 'checkout', '-q', '--orphan', 'goal')
  git(dir, 'rm', '-rq', '--cached', '.')
  git(dir, 'commit', '-q', '--allow-empty', '-m', 'empty goal')
  git(dir, 'checkout', '-q', '-f', 'main')
  const { sources, warnings } = bookSources([book], { playbookDir: tmp })
  assert.deepEqual(sources[0].branches, ['main'])
  assert.match(warnings.join('\n'), /goal in .* has no docs\//)
})

test('the customer playbook never adds books', () => {
  const playbook = fs.readFileSync(path.join(__dirname, '../../antora-playbook.jam.yml'), 'utf8')
  assert.doesNotMatch(playbook, /books\.js|jam-config|start_path: (process|docs)/)
})
