import assert from 'node:assert/strict'
import { test } from 'node:test'
import { lineOf, pairMarks, parsePlace, slotOf, sourceOffset, textOffset } from '../client/places.js'

test('a data-place reads as its text and offsets; a slot\'s names its request and slot', () => {
  assert.deepEqual(parsePlace('p:10-16'), { src: 'p', from: 10, to: 16 })
  assert.deepEqual(parsePlace('s:COV-1/12:0-7'), { src: 's:COV-1/12', from: 0, to: 7 })
  assert.equal(parsePlace('nope'), null)
  assert.deepEqual(slotOf('s:COV-1/12'), { req: 'COV-1', slot: '12' })
  assert.equal(slotOf('p'), null)
})

test('a point in rendered text maps to its source, past markup the render dropped', () => {
  const source = 'Other :mf-change[x]{req=COV-9 id=1} here *now*.'
  const text = 'Other x here now.'
  // A span whose text is its source's maps one to one.
  assert.equal(sourceOffset('here', 2, source, 36, 40), 38)
  // One whose source holds an anchor of a request not applied.
  assert.equal(sourceOffset(text, 0, source, 0, source.length), 0)
  assert.equal(sourceOffset(text, 6, source, 0, source.length), 6)
  assert.equal(sourceOffset(text, 7, source, 0, source.length), source.indexOf('x') + 1)
  assert.equal(sourceOffset(text, text.length, source, 0, source.length), source.length)
  assert.equal(textOffset(text, source.indexOf('x') + 1, source, 0, source.length), 7)
  assert.equal(textOffset('here', 38, source, 36, 40), 2)
})

test('the marks pair by their slot: a change, an insert, a delete', () => {
  const groups = pairMarks([
    { tag: 'del', place: 's:COV-1/1:0-3', req: 'COV-1' },
    { tag: 'ins', place: 's:COV-1/1:0-3', req: 'COV-1' },
    { tag: 'ins', place: 's:COV-1/2:0-5', req: 'COV-1' },
    { tag: 'del', place: 's:COV-2/4:0-0', req: 'COV-2' },
    { tag: 'ins', place: 'p:3-4', req: 'COV-1' },
  ])
  assert.deepEqual(groups.map((g) => [g.place, g.req, g.kind, g.ins, g.del]), [
    ['s:COV-1/1', 'COV-1', 'change', [1], [0]],
    ['s:COV-1/2', 'COV-1', 'insert', [2], []],
    ['s:COV-2/4', 'COV-2', 'delete', [], [3]],
  ])
})

test('an offset\'s line counts from 1', () => {
  assert.equal(lineOf('a\nb\nc', 0), 1)
  assert.equal(lineOf('a\nb\nc', 4), 3)
})
