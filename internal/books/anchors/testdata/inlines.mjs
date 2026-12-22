// inlines.mjs: the inline nodes of a page as the book build parses it, one
// node a line, for inline_test.go's parity test. Offsets are UTF-8 bytes.
import { parsePage } from '../../../../third_party/protophor/bookbuild/lib/tree.js'

const INLINE = new Set(['text', 'emphasis', 'strong', 'delete', 'inlineCode', 'html', 'break', 'link', 'image',
  'linkReference', 'imageReference', 'footnoteReference', 'textDirective'])
const TEXT = new Set(['paragraph', 'heading', 'tableCell', 'leafDirective', 'defListTerm'])

export function inlines (text) {
  const bytes = []
  let b = 0
  for (let i = 0; i < text.length; i++) {
    bytes[i] = b
    const c = text.codePointAt(i)
    b += c < 0x80 ? 1 : c < 0x800 ? 2 : c < 0x10000 ? 3 : 4
    if (c >= 0x10000) bytes[++i] = b
  }
  bytes[text.length] = b
  const lines = []
  const go = (n, depth, inText) => {
    if (inText && INLINE.has(n.type)) {
      const p = n.position
      let line = `${'  '.repeat(depth)}${n.type} ${bytes[p.start.offset]}-${bytes[p.end.offset]}`
      if (n.value !== undefined) line += ` ${JSON.stringify(n.value)}`
      if (n.url !== undefined) line += ` url=${JSON.stringify(n.url)}`
      if (n.title) line += ` title=${JSON.stringify(n.title)}`
      if (n.identifier !== undefined) line += ` id=${JSON.stringify(n.identifier)}`
      if (n.referenceType !== undefined) line += ` ref=${n.referenceType}`
      if (n.type === 'textDirective') line += ` ${n.name}`
      lines.push(line)
      if (n.type === 'image' || n.type === 'imageReference') return
      for (const c of n.children ?? []) go(c, depth + 1, true)
      return
    }
    const t = inText || TEXT.has(n.type)
    if (TEXT.has(n.type)) lines.push(`${n.type === 'leafDirective' ? 'leafDirective' : 'block'}`)
    for (const c of n.children ?? []) go(c, depth, t && !['containerDirective'].includes(n.type))
  }
  go(parsePage(text), 0, false)
  return lines.map((l) => l + '\n').join('')
}
