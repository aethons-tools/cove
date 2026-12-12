// requests.js: request anchors (the book-as-home design, §6 "Metafore",
// docs/superpowers/specs/2026-12-11-book-as-home-design.md). A page holds its
// as-is text and the anchors of the requests that change it; the build renders
// the as-is text, so each anchor gives way to what it encloses:
//   - a `:::mf-change{…}` or `:::mf-delete{…}` container, to its blocks;
//   - an `:mf-change[…]{…}` phrase, to its text;
//   - an `::mf-insert{…}` line or an `:mf-insert{…}` in a line, to nothing,
//     and a paragraph it leaves empty is dropped.
// Another request's anchor inside one goes the same way. An `mf-` directive
// in no other form is blocks.js's unknown directive. Putting a request's text
// in place is requests/overlay.js's, before the render (site()'s requests).
import { walk } from '../lib/tree.js'

const ANCHORS = {
  containerDirective: new Set(['mf-change', 'mf-delete']),
  leafDirective: new Set(['mf-insert']),
  textDirective: new Set(['mf-change', 'mf-insert'])
}

export default function requests () {
  return (tree) => dropAnchors(tree)
}

// dropAnchors replaces each request anchor in tree with the as-is text it
// encloses.
export function dropAnchors (tree) {
  let emptied = false
  walk(tree, (node, index, parent) => {
    if (!ANCHORS[node.type]?.has(node.name)) return
    const keep = node.name === 'mf-insert' ? [] : node.children.filter((c) => !c.data?.directiveLabel)
    parent.children.splice(index, 1, ...keep)
    if (!keep.length && parent.type === 'paragraph') emptied = true
    // The kept nodes may hold anchors too: go on at the first of them.
    return index
  })
  if (emptied) prune(tree)
}

// prune drops the paragraphs under node left with no text.
function prune (node) {
  if (!node.children) return
  node.children = node.children.filter((c) => c.type !== 'paragraph' || !c.children.every((t) => t.type === 'text' && !t.value.trim()))
  node.children.forEach(prune)
}
