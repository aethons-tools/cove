// tree.mjs: the directive tree of a page as the book build parses it, one
// node a line, for markdown_test.go's parity test. Offsets are UTF-8 bytes.
import { parsePage } from '../../../../third_party/protophor/bookbuild/lib/tree.js'

const TYPES = new Set(['paragraph', 'heading', 'code', 'html', 'thematicBreak', 'blockquote', 'list', 'listItem',
  'table', 'defList', 'defListDescription', 'containerDirective', 'leafDirective', 'textDirective', 'yaml'])

export function tree (text) {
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
  const BLOCKS = new Set(['root', 'blockquote', 'listItem', 'containerDirective', 'defListDescription'])
  const go = (n, depth, parent) => {
    let d = depth
    if (TYPES.has(n.type) && (n.type !== 'html' || BLOCKS.has(parent))) {
      const p = n.position
      let line = `${'  '.repeat(depth)}${n.type} ${bytes[p.start.offset]}-${bytes[p.end.offset]}`
      if (n.type.endsWith('Directive')) {
        const attrs = Object.keys(n.attributes ?? {}).sort().map((k) => `${k}=${JSON.stringify(n.attributes[k])}`)
        line += ` ${n.name} {${attrs.join(' ')}}`
        const kids = n.children.filter((c) => !c.data?.directiveLabel)
        if (n.type !== 'containerDirective' && kids.length) line += ` label=${bytes[kids[0].position.start.offset]}-${bytes[kids.at(-1).position.end.offset]}`
      }
      if (n.data?.directiveLabel) line += ' LABEL'
      lines.push(line)
      d++
    }
    if (n.type === 'image') return
    for (const c of n.children ?? []) go(c, d, n.type)
  }
  go(parsePage(text), 0, undefined)
  return lines.map((l) => l + "\n").join("")
}
