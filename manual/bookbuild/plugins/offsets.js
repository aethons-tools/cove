// offsets.js (rehype), for the preview only: wraps each rendered text node
// that comes from the page's source in <span data-o="offset">, its offset in
// the page's text, so the editor maps a click back to the source.
import { walk } from '../lib/tree.js'

export default function offsets () {
  return (tree) => {
    walk(tree, (node, index, parent) => {
      const o = node.position?.start?.offset
      if (node.type !== 'text' || o === undefined || parent.type === 'root') return
      parent.children[index] = { type: 'element', tagName: 'span', properties: { dataO: o }, children: [node] }
      return index + 1
    })
  }
}
