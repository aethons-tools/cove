// internal.js: team-only content (markdown-books.adoc, "Team-only content").
// The customer build drops each `:::internal` container and `:internal[…]`
// phrase, and a paragraph left empty; the team build marks them with the class
// `internal`, which book.css draws as a dashed "Team" box around a container
// and a dotted underline under a phrase. Whole pages and areas are the site
// step's to drop.
import { walk } from '../lib/tree.js'

export default function internal ({ build }) {
  return (tree) => dropInternal(tree, build)
}

const isInternal = (node) =>
  (node.type === 'containerDirective' || node.type === 'textDirective') && node.name === 'internal'

// dropInternal drops (customer) or marks (team) the team-only content in tree.
export function dropInternal (tree, build) {
  walk(tree, (node, index, parent) => {
    if (!isInternal(node)) return
    if (build === 'customer') {
      parent.children.splice(index, 1)
      return index
    }
    node.data = {
      ...node.data,
      hName: node.type === 'containerDirective' ? 'div' : 'span',
      hProperties: { className: ['internal'] }
    }
  })
  if (build !== 'customer') return
  walk(tree, (node, index, parent) => {
    if (node.type !== 'paragraph' || node.children.some((c) => c.type !== 'text' || c.value.trim())) return
    parent.children.splice(index, 1)
    return index
  })
}
