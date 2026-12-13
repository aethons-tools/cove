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
//
// Marked with places (requests/overlay.js), a change's old text, `kind=was`,
// is a <del class="overlay-was">, and with options.places each <ins> and
// <del>, and the <div> around it, has its slot's place as data-place,
// `s:<req>/<slot>:0-<end>`, the whole of the slot's text: a change's <del>
// and <ins> have the same place (plugins/places.js).
import { slotEnd } from '../lib/places.js'
import { walk } from '../lib/tree.js'

export default function overlay (context) {
  if (!context.overlay) return
  const titles = context.overlay.titles ?? new Map()
  const name = (req) => titles.has(req) ? `${req}: ${titles.get(req)}` : req
  // place is a marker's slot's place, or nothing.
  const place = (node) => {
    const { req, slot } = node.attributes ?? {}
    if (!context.places || slot === undefined) return {}
    const src = `s:${req}/${slot}`
    return { dataPlace: `${src}:0-${slotEnd(context.page.places, src)}` }
  }
  const at = { name, place }
  return (tree) => {
    walk(tree, (node) => {
      if (node.type === 'textDirective' && node.name === 'overlay') {
        const req = node.attributes?.req ?? ''
        node.data = node.attributes?.kind === 'was'
          ? { ...node.data, hName: 'del', hProperties: { className: ['overlay-was'], dataReq: req, ...place(node) } }
          : { ...node.data, hName: 'ins', hProperties: { className: ['overlay-new'], dataReq: req, title: name(req), ...place(node) } }
        return
      }
      if (node.children) node.children = wrap(node.children, at)
    })
  }
}

// wrap returns children with each passage between a leaf `overlay` and its
// `overlay-end` in a marker; a passage inside one is wrapped when walk enters
// it.
function wrap (children, at) {
  const out = []
  const open = [] // [{node, children}] of the markers still open
  for (const node of children) {
    const into = open.at(-1)?.children ?? out
    if (node.type === 'leafDirective' && node.name === 'overlay') {
      open.push({ node, children: [] })
    } else if (node.type === 'leafDirective' && node.name === 'overlay-end') {
      const o = open.pop()
      if (o) (open.at(-1)?.children ?? out).push(marker(o.node, o.children, at))
    } else into.push(node)
  }
  // A marker with no end (the page's text cut it short) takes what follows it.
  while (open.length) {
    const o = open.pop()
    ;(open.at(-1)?.children ?? out).push(marker(o.node, o.children, at))
  }
  return out
}

// marker is a marked passage: the request's name, then the blocks in an <ins>
// or a <del>; a change's old text is the blocks in a <del>.
function marker (node, children, { name, place }) {
  const req = node.attributes?.req ?? ''
  const kind = node.attributes?.kind
  if (kind === 'was') {
    return { type: 'overlayText', position: node.position, data: { hName: 'del', hProperties: { className: ['overlay-was'], dataReq: req, ...place(node) } }, children }
  }
  const old = kind === 'old'
  const label = {
    type: 'overlayName',
    data: {
      hName: 'div',
      hProperties: { className: ['change-nav'] },
      hChildren: [{ type: 'element', tagName: 'span', properties: { className: ['change-name'] }, children: [{ type: 'text', value: name(req) }] }]
    }
  }
  const body = { type: 'overlayText', data: { hName: old ? 'del' : 'ins', hProperties: place(node) }, children }
  return {
    type: 'overlayMarker',
    position: node.position,
    data: { hName: 'div', hProperties: { className: [old ? 'overlay-old' : 'overlay-new'], dataReq: req, ...place(node) } },
    children: [label, body]
  }
}
