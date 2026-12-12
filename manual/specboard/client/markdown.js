// Markdown highlighting for CodeMirror: a line-oriented stream language for
// what a Markdown book page holds (markdown-books.adoc): front matter,
// headings, fences, directives (:::note, ::change), lists, quotes, tables,
// comments, and the inline marks in a paragraph.
import { HighlightStyle, StreamLanguage, syntaxHighlighting } from '@codemirror/language'
import { tags as t } from '@lezer/highlight'

const FENCE = /^ {0,3}(`{3,}|~{3,})/

export const markdownLanguage = StreamLanguage.define({
  name: 'markdown',
  startState: () => ({ line: 0, front: false, fence: null, comment: false }),
  copyState: (s) => ({ ...s }),
  blankLine: (state) => { state.line++ },
  token (stream, state) {
    if (stream.sol()) {
      const line = stream.string
      state.line++
      if (state.line === 1 && line.trimEnd() === '---') {
        state.front = true
        stream.skipToEnd()
        return 'processingInstruction'
      }
      if (state.front) {
        if (/^(---|\.\.\.)\s*$/.test(line)) {
          state.front = false
          stream.skipToEnd()
          return 'processingInstruction'
        }
        if (stream.match(/^[\w-]+:/)) return 'attributeName'
        stream.skipToEnd()
        return 'meta'
      }
      if (state.fence) {
        const f = FENCE.exec(line)
        if (f && f[1][0] === state.fence[0] && f[1].length >= state.fence.length && !line.slice(f[0].length).trim()) {
          state.fence = null
          stream.skipToEnd()
          return 'processingInstruction'
        }
        stream.skipToEnd()
        return 'monospace'
      }
      if (state.comment) {
        if (line.includes('-->')) state.comment = false
        stream.skipToEnd()
        return 'comment'
      }
      const f = FENCE.exec(line)
      if (f) {
        state.fence = f[1]
        stream.skipToEnd()
        return 'processingInstruction'
      }
      if (/^\s*<!--/.test(line)) {
        if (!line.includes('-->')) state.comment = true
        stream.skipToEnd()
        return 'comment'
      }
      if (/^ {0,3}#{1,6}(\s|$)/.test(line)) { stream.skipToEnd(); return 'heading' }
      if (/^ {0,3}:{2,}/.test(line)) { stream.skipToEnd(); return 'keyword' }
      if (/^ {0,3}([-*_])(\s*\1){2,}\s*$/.test(line)) { stream.skipToEnd(); return 'processingInstruction' }
      if (stream.match(/^ {0,3}>\s?/)) return 'quote'
      if (stream.match(/^\s*([-*+]|\d+[.)])\s/)) return 'list'
      if (stream.match(/^: /)) return 'list'
      if (/^\s*\|?\s*:?-{3,}:?\s*(\|\s*:?-{3,}:?\s*)*\|?\s*$/.test(line) && line.includes('-')) { stream.skipToEnd(); return 'meta' }
    }
    if (stream.match(/^!?\[[^\]]*\]\([^)]*\)/)) return 'link'
    if (stream.match(/^\[[^\]]*\]\[[^\]]*\]/)) return 'link'
    if (stream.match(/^:[a-z]+\[[^\]]*\](\{[^}]*\})?/)) return 'keyword'
    if (stream.match(/^<https?:\/\/[^>]+>/) || stream.match(/^https?:\/\/[^\s)]+/)) return 'url'
    if (stream.match(/^`[^`]+`/)) return 'monospace'
    if (stream.match(/^(\*\*|__)(?=\S)[^]*?\S\1/)) return 'strong'
    if (stream.match(/^([*_])(?=\S)[^*_]*?\S\1/)) return 'emphasis'
    if (stream.match(/^\|/)) return 'meta'
    if (stream.match(/^<!--.*?-->/)) return 'comment'
    stream.next()
    stream.eatWhile(/[^`*_![<:h|]/)
    return null
  },
})

const style = HighlightStyle.define([
  { tag: t.heading, fontWeight: '700', color: '#1864ab' },
  { tag: t.strong, fontWeight: '700' },
  { tag: t.emphasis, fontStyle: 'italic' },
  { tag: t.monospace, color: '#5f3dc4' },
  { tag: [t.link, t.url], color: '#1971c2', textDecoration: 'underline' },
  { tag: t.comment, color: '#868e96', fontStyle: 'italic' },
  { tag: [t.meta, t.attributeName], color: '#2b8a3e' },
  { tag: t.keyword, color: '#c2255c' },
  { tag: t.processingInstruction, color: '#e8590c' },
  { tag: [t.list, t.quote], color: '#e8590c' },
])

export const markdown = () => [markdownLanguage, syntaxHighlighting(style)]
