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

  test('a slot\'s text that isn\'t a block scalar is counted from its first line', () => {
    const root = book({
      'metafore/books/guide/a.md': '# A\n\n:::mf-change{req=COV-1 id=1}\nOld.\n:::\n',
      'metafore/requests/COV-1/request.yml': 'title: T\nchangelog: C\nslots:\n  1:\n    anchored: sha256:5e7c29a6b2d4e1d3f8b2a8e0c1b2f8a6d5e4c3b2a1f0e9d8c7b6a5f4e3d2c1b0\n    text: "New\n\n      :mf-insert{req=COV-9 id=1}"\n'
    })
    assert.deepEqual(check(root).map(row), [
      ['decision', 'stale', 'COV-1', '1', 'metafore/books/guide/a.md', 3],
      ['error', 'no-request', 'COV-9', '1', yml('COV-1'), 7]
    ])
  })
})
