// internal.js: team-only content (markdown-books.adoc, "Team-only content").
// The customer build drops each `:::internal` container and `:internal[…]`
// phrase, and a paragraph, list item or list left empty; the team build marks them with the class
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
  if (build === 'customer') prune(tree)
}

// prune drops the paragraphs, list items and lists under node that are empty
// once their children are pruned, and says whether node is such a one.
function prune (node) {
  if (!node.children) return false
  node.children = node.children.filter((c) => !prune(c))
  if (node.type === 'paragraph') return node.children.every((c) => c.type === 'text' && !c.value.trim())
  return (node.type === 'listItem' || node.type === 'list') && node.children.length === 0
}
