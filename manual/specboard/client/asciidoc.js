// AsciiDoc highlighting for CodeMirror: a line-oriented stream language for
// what a book page holds (headings, attribute entries, block attributes and
// macros, delimiters, lists, comments) and the inline marks in a paragraph.
import { HighlightStyle, StreamLanguage, syntaxHighlighting } from '@codemirror/language'
import { tags as t } from '@lezer/highlight'

const DELIMITER = /^(-{4,}|={4,}|\*{4,}|_{4,}|\+{4,}|\.{4,}|\/{4,}|\|===|```.*)\s*$/

export const asciidocLanguage = StreamLanguage.define({
  name: 'asciidoc',
  startState: () => ({ comment: false, verbatim: null }),
  copyState: (s) => ({ ...s }),
  token (stream, state) {
    if (stream.sol()) {
      const line = stream.string
      if (state.comment) {
        if (/^\/{4,}\s*$/.test(line)) state.comment = false
        stream.skipToEnd()
        return 'comment'
      }
      if (/^\/{4,}\s*$/.test(line)) {
        state.comment = true
        stream.skipToEnd()
        return 'comment'
      }
      if (state.verbatim) {
        if (line.trimEnd() === state.verbatim) state.verbatim = null
        stream.skipToEnd()
        return state.verbatim ? 'monospace' : 'processingInstruction'
      }
      if (/^(-{4,}|\.{4,}|\+{4,}|```)/.test(line) && DELIMITER.test(line)) {
        state.verbatim = line.startsWith('```') ? '```' : line.trimEnd()
        stream.skipToEnd()
        return 'processingInstruction'
      }
      if (DELIMITER.test(line)) { stream.skipToEnd(); return 'processingInstruction' }
      if (/^\/\//.test(line)) { stream.skipToEnd(); return 'comment' }
      if (/^={1,6}\s/.test(line)) { stream.skipToEnd(); return 'heading' }
      if (stream.match(/^:!?[\w-]+!?:/)) return 'attributeName'
      if (/^\[.*\]\s*$/.test(line)) { stream.skipToEnd(); return 'meta' }
      if (/^\.[^.\s]/.test(line)) { stream.skipToEnd(); return 'strong' }
      if (stream.match(/^[\w-]+::\S*?\[/)) { stream.skipTo(']') || stream.skipToEnd(); stream.next(); return 'keyword' }
      if (stream.match(/^\s*(\*+|\.+|-|\d+\.)\s/)) return 'list'
    }
    if (stream.match(/^(xref|link|image|footnote|kbd|btn|menu):[^\s[]*\[[^\]]*\]/)) return 'link'
    if (stream.match(/^<<[^>]+>>/)) return 'link'
    if (stream.match(/^https?:\/\/[^\s[]+(\[[^\]]*\])?/)) return 'url'
    if (stream.match(/^`[^`]+`/) || stream.match(/^\+[^+]+\+/)) return 'monospace'
    if (stream.match(/^\*[^*\s][^*]*\*/)) return 'strong'
    if (stream.match(/^_[^_\s][^_]*_/)) return 'emphasis'
    if (stream.match(/^\{[\w-]+\}/)) return 'variableName'
    stream.next()
    stream.eatWhile(/[^`*_+{xlifkbmh<]/)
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
  { tag: t.list, color: '#e8590c' },
  { tag: t.variableName, color: '#0c8599' },
])

export const asciidoc = () => [asciidocLanguage, syntaxHighlighting(style)]
