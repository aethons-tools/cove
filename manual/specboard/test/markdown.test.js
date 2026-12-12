import assert from 'node:assert/strict'
import { test } from 'node:test'
import { StringStream } from '@codemirror/language'
import { markdownLanguage } from '../client/markdown.js'

// tokens runs the Markdown highlighter over text: each line's tokens and
// their styles, as the editor sees them.
function tokens (text) {
  const parser = markdownLanguage.streamParser
  const state = parser.startState(2)
  return text.split('\n').map((line) => {
    if (!line) {
      parser.blankLine(state, 2)
      return []
    }
    const stream = new StringStream(line, 2, 2)
    const out = []
    while (!stream.eol()) {
      const style = parser.token(stream, state)
      if (style) out.push([stream.current(), style])
      stream.start = stream.pos
    }
    return out
  })
}

test('the editor highlights a Markdown page: front matter, headings, fences, directives, links', () => {
  const lines = tokens([
    '---',
    'id: x',
    '---',
    '# Title',
    '',
    'See [the page](page.md), `code` and **bold**.',
    '```mermaid alt="A"',
    '# not a heading',
    '```',
    ':::note',
    '- an item',
  ].join('\n'))
  assert.deepEqual(lines[0], [['---', 'processingInstruction']])
  assert.deepEqual(lines[1][0], ['id:', 'attributeName'])
  assert.deepEqual(lines[3], [['# Title', 'heading']])
  assert.deepEqual(lines[5].filter(([, s]) => s !== null), [['[the page](page.md)', 'link'], ['`code`', 'monospace'], ['**bold**', 'strong']])
  assert.deepEqual(lines[7], [['# not a heading', 'monospace']])
  assert.deepEqual(lines[9], [[':::note', 'keyword']])
  assert.deepEqual(lines[10][0], ['- ', 'list'])
})
