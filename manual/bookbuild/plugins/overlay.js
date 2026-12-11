// overlay.js: when options.overlay is given, renders the markers of a page
// that requests/overlay.js has applied requests to, so a reviewer sees which
// request changed what. Each marked passage names its request, as a change
// site in changes.js does:
//   - `::overlay{req=… kind=new}` … `::overlay-end`, the blocks a request put
//     in place, is a <div class="overlay-new"> holding the request's name and
//     the blocks in an <ins>;
//   - `::overlay{req=… kind=old}` … `::overlay-end`, the blocks it removes, is
//     a <div class="overlay-old"> holding its name and the blocks in a <del>,
//     struck through;
//   - `:overlay[…]{req=…}`, the text it put in a line, is an
//     <ins class="overlay-new"> with the request's name as its title.
// Each has the request's id as data-req. options.overlay.titles (a Map of id to
// title) gives the names their titles. Without options.overlay, a marker is
// blocks.js's unknown directive.
import { walk } from '../lib/tree.js'

export default function overlay (context) {
  if (!context.overlay) return
  const titles = context.overlay.titles ?? new Map()
  const name = (req) => titles.has(req) ? `${req}: ${titles.get(req)}` : req
  return (tree) => {
    walk(tree, (node) => {
      if (node.type === 'textDirective' && node.name === 'overlay') {
        const req = node.attributes?.req ?? ''
        node.data = { ...node.data, hName: 'ins', hProperties: { className: ['overlay-new'], dataReq: req, title: name(req) } }
        return
      }
      if (node.children) node.children = wrap(node.children, name)
    })
  }
}

// wrap returns children with each passage between a leaf `overlay` and its
// `overlay-end` in a marker; a passage inside one is wrapped when walk enters
// it.
function wrap (children, name) {
  const out = []
  const open = [] // [{node, children}] of the markers still open
  for (const node of children) {
    const into = open.at(-1)?.children ?? out
    if (node.type === 'leafDirective' && node.name === 'overlay') {
      open.push({ node, children: [] })
    } else if (node.type === 'leafDirective' && node.name === 'overlay-end') {
      const o = open.pop()
      if (o) (open.at(-1)?.children ?? out).push(marker(o.node, o.children, name))
    } else into.push(node)
  }
  // A marker with no end (the page's text cut it short) takes what follows it.
  while (open.length) {
    const o = open.pop()
    ;(open.at(-1)?.children ?? out).push(marker(o.node, o.children, name))
  }
  return out
}

// marker is a marked passage: the request's name, then the blocks in an <ins>
// or a <del>.
function marker (node, children, name) {
  const req = node.attributes?.req ?? ''
  const old = node.attributes?.kind === 'old'
  const label = {
    type: 'overlayName',
    data: {
      hName: 'div',
      hProperties: { className: ['change-nav'] },
      hChildren: [{ type: 'element', tagName: 'span', properties: { className: ['change-name'] }, children: [{ type: 'text', value: name(req) }] }]
    }
  }
  const body = { type: 'overlayText', data: { hName: old ? 'del' : 'ins' }, children }
  return {
    type: 'overlayMarker',
    position: node.position,
    data: { hName: 'div', hProperties: { className: [old ? 'overlay-old' : 'overlay-new'], dataReq: req } },
    children: [label, body]
  }
}
