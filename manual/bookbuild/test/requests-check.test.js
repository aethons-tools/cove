import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { book } from './helpers.js'
import { check, failed } from '../requests/check.js'

const FIXTURE = fileURLToPath(new URL('fixture-requests-check', import.meta.url))
const PAGE = 'metafore/books/guide/start.md'
const yml = (id) => `metafore/requests/${id}/request.yml`

// row returns a finding as [level, code, req, slot, file, line].
const row = (f) => [f.level, f.code, f.req, f.slot, f.file, f.line]

describe('check: the fixture repository', () => {
  const findings = check(FIXTURE)

  test('finds each problem once, at its file and line, sorted', () => {
    assert.deepEqual(findings.map(row), [
      ['error', 'self-nested', 'COV-1', '2', PAGE, 9],
      ['decision', 'conflict', 'COV-2', '1', PAGE, 13],
      ['error', 'slot-mismatch', 'COV-2', '1', PAGE, 13],
      ['error', 'duplicate-slot', 'COV-1', '3', PAGE, 16],
      ['error', 'no-request', 'COV-9', '1', PAGE, 18],
      ['error', 'unknown-slot', 'COV-1', '9', PAGE, 20],
      ['decision', 'stale', 'COV-3', '1', PAGE, 22],
      ['error', 'bad-anchor', undefined, undefined, PAGE, 26],
      ['decision', 'unanchored', 'COV-1', '5', yml('COV-1'), 12],
      ['error', 'unknown-slot', 'COV-4', '2', yml('COV-3'), 10],
      ['decision', 'not-after', 'COV-5', '1', yml('COV-3'), 10],
      ['info', 'after-blocked', 'COV-4', undefined, yml('COV-4'), 3],
      ['decision', 'stale', 'COV-5', undefined, yml('COV-5'), 4],
      ['error', 'bad-request', 'COV-6', undefined, yml('COV-6'), 1],
      ['error', 'bad-request', 'COV-7', undefined, 'metafore/requests/COV-7', null]
    ])
  })

  test('each finding has a message', () => {
    for (const f of findings) assert.ok(f.message, JSON.stringify(f))
    assert.equal(findings.find((f) => f.code === 'after-blocked').message, 'COV-4 is after COV-3, which is still open')
  })

  test('errors fail the gate; decisions and info don\'t', () => {
    assert.equal(failed(findings), true)
    assert.equal(failed(findings.filter((f) => f.level !== 'error')), false)
  })
})

describe('check', () => {
  test('a repository with no requests has no findings', () => {
    assert.deepEqual(check(book({ 'metafore/books/guide/a.md': '# A\n' })), [])
  })

  test('a request whose anchors all fit has none', () => {
    const root = book({
      'metafore/books/guide/a.md': '# A\n\nRun it :mf-insert{req=COV-1 id=1}\n',
      'metafore/requests/COV-1/request.yml': 'title: T\nchangelog: C\nslots:\n  1:\n    text: twice\n'
    })
    assert.deepEqual(check(root), [])
  })

  test('an anchor in a literal block scalar is at its own line', () => {
    const root = book({
      'metafore/books/guide/a.md': '# A\n\n::mf-insert{req=COV-1 id=1}\n',
      'metafore/requests/COV-1/request.yml': 'title: T\nchangelog: C\nslots:\n  1:\n    text: |\n      One.\n\n      :mf-insert{req=COV-9 id=1}\n'
    })
    assert.deepEqual(check(root).map(row), [['error', 'no-request', 'COV-9', '1', yml('COV-1'), 8]])
  })

  test('an anchor in a slot\'s text that isn\'t a literal block scalar is at the text: line', () => {
    const page = { 'metafore/books/guide/a.md': '# A\n\n::mf-insert{req=COV-1 id=1}\n' }
    const head = 'title: T\nchangelog: C\nslots:\n  1:\n'
    for (const text of [
      '    text: >\n      One\n      two\n      three\n      :mf-insert{req=COV-9 id=1}\n',
      '    text: "New\n\n      :mf-insert{req=COV-9 id=1}"\n',
      '    text: New\n\n      more :mf-insert{req=COV-9 id=1}\n'
    ]) {
      const root = book({ ...page, 'metafore/requests/COV-1/request.yml': head + text })
      assert.deepEqual(check(root).map(row), [['error', 'no-request', 'COV-9', '1', yml('COV-1'), 5]], text)
    }
  })

  test('a bad-anchor and a conflict in a slot\'s text are at their lines there', () => {
    const root = book({
      'metafore/books/guide/a.md': '# A\n\n::mf-insert{req=COV-1 id=1}\n',
      'metafore/requests/COV-1/request.yml': 'title: T\nchangelog: C\nslots:\n  1:\n    text: |\n      One :mf-change[a :mf-insert{req=COV-3 id=1}]{req=COV-2 id=1}.\n\n      Two :mf-delete[b]{req=COV-2 id=2}.\n',
      'metafore/requests/COV-2/request.yml': 'title: T\nchangelog: C\nafter: [COV-1]\nslots:\n  1:\n    anchored: sha256:3f39d5c348e5b79d06e842c114e6cc571583bbf44e4b0ebfda1a01ec05745d43\n    text: x\n',
      'metafore/requests/COV-3/request.yml': 'title: T\nchangelog: C\nafter: [COV-1]\nslots:\n  1:\n    text: y\n'
    })
    const found = check(root).filter((f) => f.code !== 'after-blocked' && f.code !== 'stale')
    assert.deepEqual(found.map(row), [
      ['decision', 'conflict', 'COV-3', '1', yml('COV-1'), 6],
      ['error', 'bad-anchor', undefined, undefined, yml('COV-1'), 8]
    ])
  })

  test('an after-cycle is at each request\'s after', () => {
    const root = book({
      'metafore/books/guide/a.md': '# A\n\n::mf-insert{req=COV-1 id=1}\n\n::mf-insert{req=COV-2 id=1}\n',
      'metafore/requests/COV-1/request.yml': 'title: T\nchangelog: C\nafter: [COV-2]\nslots:\n  1:\n    text: a\n',
      'metafore/requests/COV-2/request.yml': 'title: T\nchangelog: C\nslots:\n  1:\n    text: b\nafter: [COV-1]\n'
    })
    assert.deepEqual(check(root).filter((f) => f.code === 'after-cycle').map(row), [
      ['decision', 'after-cycle', 'COV-1', undefined, yml('COV-1'), 3],
      ['decision', 'after-cycle', 'COV-2', undefined, yml('COV-2'), 6]
    ])
  })

  test('a request.yml that is a directory is a bad-request, not a crash', () => {
    const root = book({ 'metafore/books/guide/a.md': '# A\n', 'metafore/requests/COV-1/request.yml/x': '' })
    assert.deepEqual(check(root).map(row), [['error', 'bad-request', 'COV-1', undefined, 'metafore/requests/COV-1', null]])
  })
})
