import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'

// treeLink stands alone in client/app.js, which needs a browser to load, so
// the test runs its source.
const source = readFileSync(new URL('../client/app.js', import.meta.url), 'utf8')
const fn = /^function treeLink \(it\) \{\n[\s\S]*?\n\}\n/m.exec(source)
assert.ok(fn, 'client/app.js has no `function treeLink (it) {` … `}` at the start of its lines')
const treeLink = new Function(`${fn[0]}return treeLink`)()

test('the tree shows a page\'s label and its module:path as the tooltip', () => {
  assert.deepEqual(treeLink({ module: 'ROOT', path: 'usage/jam/attachments.adoc', label: 'Attachments' }),
    { text: 'Attachments', name: 'ROOT:usage/jam/attachments.adoc' })
  assert.deepEqual(treeLink({ module: 'projects', path: 'keys/rotate.adoc', label: '' }),
    { text: 'rotate', name: 'projects:keys/rotate.adoc' })
})

test('a Markdown page\'s tooltip is its path in the book', () => {
  assert.deepEqual(treeLink({ area: 'usage', path: 'usage/jam/serve.md', label: 'Serving' }), { text: 'Serving', name: 'usage/jam/serve.md' })
  assert.deepEqual(treeLink({ area: '', path: 'decisions/0001.md', label: '' }), { text: '0001', name: 'decisions/0001.md' })
})
