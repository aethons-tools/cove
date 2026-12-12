// places.js (rehype), with options.places: each rendered block and text node
// says where its text comes from, in data-place: `p:<start>-<end>`, offsets
// in the page's own source, or `s:<req>/<slot>:<start>-<end>`, offsets in a
// slot's text (book-build.md, "Rendering a page"), so the spec board maps a
// click or a selection on the page to a page or a slot. A page whose text
// has requests applied, marked, has its places in page.places
// (requests/overlay.js with places); without, its text is its source. A text
// node goes in a <span data-place>; the whitespace between a table's tags
// stays as it is: a <span> can't go there. A block that plugins/overlay.js
// gave a slot's place keeps it.
import { identity, lookup } from '../lib/places.js'
import { walk } from '../lib/tree.js'

const TABLE_PARTS = new Set(['table', 'thead', 'tbody', 'tfoot', 'tr'])
const BLOCKS = new Set(['p', 'h1', 'h2', 'h3', 'h4', 'h5', 'h6', 'blockquote', 'pre', 'ul', 'ol', 'li',
  'dl', 'dt', 'dd', 'table', 'thead', 'tbody', 'tfoot', 'tr', 'th', 'td', 'hr', 'div', 'figure', 'ins', 'del'])

export default function places (context) {
  const map = context.page.places ?? identity(context.page.text)
  const place = (node) => {
    const { start, end } = node.position ?? {}
    if (start?.offset === undefined || end?.offset === undefined) return
    return lookup(map, start.offset, end.offset)
  }
  return (tree) => {
    walk(tree, (node, index, parent) => {
      if (node.type === 'element') {
        if (!BLOCKS.has(node.tagName) || node.properties.dataPlace !== undefined) return
        const p = place(node)
        if (p) node.properties.dataPlace = p
        return
      }
      if (node.type !== 'text' || parent.type === 'root') return
      if (TABLE_PARTS.has(parent.tagName) && !node.value.trim()) return
      const p = place(node)
      if (!p) return
      parent.children[index] = { type: 'element', tagName: 'span', properties: { dataPlace: p }, children: [node] }
      return index + 1
    })
  }
}
