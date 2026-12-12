// offsets.js (rehype), for the preview only: wraps each rendered text node
// that comes from the page's source in <span data-o="offset">, its offset in
// the page's text, so the editor maps a click back to the source. The
// whitespace between a table's tags stays as it is: a <span> can't go there.
import { walk } from '../lib/tree.js'

const TABLE_PARTS = new Set(['table', 'thead', 'tbody', 'tfoot', 'tr'])

export default function offsets () {
  return (tree) => {
    walk(tree, (node, index, parent) => {
      const o = node.position?.start?.offset
      if (node.type !== 'text' || o === undefined || parent.type === 'root') return
      if (TABLE_PARTS.has(parent.tagName) && !node.value.trim()) return
      parent.children[index] = { type: 'element', tagName: 'span', properties: { dataO: o }, children: [node] }
      return index + 1
    })
  }
}
