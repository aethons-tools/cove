// requests/overlay.js: Overlay (metafore-requests.md in the architecture book,
// "The commands", after the book-as-home design's §6 "Metafore"): the pages
// with the chosen requests applied in memory, in `after` order, so a reviewer
// sees a request rendered. It changes nothing on disk.
//
// The marked text keeps what each request changed in view, as directives the
// book build's plugins/overlay.js renders:
//   ::overlay{req=… kind=new} … ::overlay-end   blocks a request put in place
//   ::overlay{req=… kind=old} … ::overlay-end   blocks a request removes
//   :overlay[…]{req=…}                         text a request put in a line
// They are leaf and text directives, so they nest in any container a page
// has, and a later request's anchors in an earlier one's text stay anchors.
// With places, each marker names its slot too (slot=…), and a change keeps
// the text it replaces, before the new, marked as the old text:
//   ::overlay{req=… slot=… kind=was} … ::overlay-end   blocks a change replaces
//   :overlay[…]{req=… slot=… kind=was}                text a change replaces
import fs from 'node:fs'
import path from 'node:path'
import { identity, pointAt, sub } from '../lib/places.js'
import { SKIP, parsePage, walk } from '../lib/tree.js'
import { REQUESTS, findAnchors, goesRound, model } from './model.js'

// overlay returns the pages of the repository at root with the requests ids
// names ([id], or 'all' for All requests) applied:
//   pages: Map<page, text>, the text applied, by its path under
//     metafore/books/ (the new pages in, the removed pages out);
//   marked: Map<page, text>, the same with the markers above;
//   files: Map<path, file>, the new files that aren't pages, by their path
//     under metafore/books/, to their file on disk;
//   applied: [id], in the order applied;
//   left: [{req, reason, with?: [id]}], the requests left out, reason being
//     'unknown' (no such request), 'broken' (its request.yml can't be read),
//     'errors' (it has format errors), 'conflict' (with the requests it's in
//     conflict with), 'not-after' (with the requests whose slot text holds
//     its anchors, not in its after: Overlay can't order the two), 'after'
//     (with the left-out requests in its after), or 'cycle' (its after goes
//     round);
//   changes: Map<id, {changed: [page], added: [page], removed: [{page,
//     text}]}>, for each request applied, the pages (and nav files) whose
//     text it changed, the new pages it put in, and the pages it removed,
//     with their marked text when it removed them;
//   requests: model()'s requests, for their titles;
//   places: with options.places, Map<page, map>, where each page's marked
//     text comes from (lib/places.js), for render()'s places.
// Naming a request names the requests in its after too.
export function overlay (root, ids, options = {}) {
  const m = model(root)
  const left = []
  const leave = (req, reason, more) => left.push({ req, reason, ...more })

  const seen = new Set()
  const chosen = new Set()
  const choose = (id) => {
    if (seen.has(id)) return
    seen.add(id)
    if (m.broken.has(id)) return leave(id, 'broken')
    if (!m.requests.has(id)) return leave(id, 'unknown')
    chosen.add(id)
    // An after entry that has landed isn't there, and isn't chosen.
    for (const a of m.requests.get(id).after) if (m.requests.has(a) || m.broken.has(a)) choose(a)
  }
  for (const id of ids === 'all' ? [...m.requests.keys(), ...m.broken] : ids) choose(id)

  const out = new Set(left.map((l) => l.req))
  for (const id of [...chosen].sort()) {
    const state = m.states.get(id)
    if (state.errors) leave(id, 'errors')
    else if (state.conflicts.length) leave(id, 'conflict', { with: state.conflicts })
    else if (state.notAfter.length) leave(id, 'not-after', { with: state.notAfter })
    else continue
    out.add(id)
  }
  // A request after one left out is left out, and so on.
  for (let more = true; more;) {
    more = false
    for (const id of [...chosen].sort()) {
      if (out.has(id)) continue
      const after = m.requests.get(id).after.filter((a) => out.has(a))
      if (!after.length) continue
      leave(id, 'after', { with: after })
      out.add(id)
      more = true
    }
  }

  const order = sort([...chosen].filter((id) => !out.has(id)), (id) => m.requests.get(id).after)
  for (const id of order.cycle) {
    const after = m.requests.get(id).after.filter((a) => order.cycle.includes(a))
    if (goesRound(id, (a) => m.requests.get(a).after.filter((b) => order.cycle.includes(b)))) leave(id, 'cycle')
    else leave(id, 'after', { with: after })
  }

  const marked = new Map(m.pages)
  const places = options.places ? new Map([...m.pages].map(([p, text]) => [p, identity(text)])) : undefined
  const files = new Map()
  const changes = new Map()
  for (const id of order.sorted) {
    const r = m.requests.get(id)
    const changed = new Set()
    const added = new Set()
    const removed = []
    for (const [page, text] of marked) {
      if (!text.includes(id)) continue
      const placed = place(text, r, places?.get(page))
      if (placed !== text) changed.add(page)
      marked.set(page, placed)
    }
    for (const p of r.files) {
      const file = path.join(root, REQUESTS, id, ...p.split('/'))
      if (!p.endsWith('.md')) files.set(p, file)
      else {
        ;(marked.has(p) ? changed : added).add(p)
        marked.set(p, fs.readFileSync(file, 'utf8'))
        places?.set(p, identity(marked.get(p)))
      }
    }
    for (const p of r.removes.keys()) {
      if (!marked.has(p)) continue
      removed.push({ page: p, text: marked.get(p) })
      marked.delete(p)
      places?.delete(p)
      changed.delete(p)
      added.delete(p)
    }
    changes.set(id, { changed: [...changed].sort(), added: [...added].sort(), removed: removed.sort((x, y) => x.page < y.page ? -1 : 1) })
  }
  const pages = new Map([...marked].map(([p, text]) => [p, unmark(text)]))
  return { pages, marked, files, applied: order.sorted, left, changes, requests: m.requests, ...(places && { places }) }
}

// sort returns ids in an order where each comes after the ones before(id)
// names among them, else by id; those it can't order, as their befores go
// round, are its cycle.
function sort (ids, before) {
  const sorted = []
  const todo = new Set(ids.sort())
  for (let more = true; more;) {
    more = false
    for (const id of todo) {
      if (before(id).some((b) => todo.has(b))) continue
      sorted.push(id)
      todo.delete(id)
      more = true
      break
    }
  }
  return { sorted, cycle: [...todo] }
}

// place returns text with request r's anchors replaced, marked: a change's
// or an insert's by its slot's text, and a delete's by what it encloses,
// marked as removed. Given map, text's places (lib/places.js), it marks
// places' way, and updates map to the text it returns.
export function place (text, r, map) {
  const anchors = findAnchors(text).anchors.filter((a) => a.req === r.id).sort((x, y) => y.start - x.start)
  for (const a of anchors) {
    const slot = r.slots.get(a.id)
    const lead = text.slice(text.lastIndexOf('\n', a.start - 1) + 1, a.start)
    // The prefix of the anchor's container (a list item, a quote) for each
    // line after the first.
    const prefix = /^[\s>*+\-\d.)]*$/.test(lead) ? lead.replace(/[^\s>]/g, ' ') : ''
    // by is the anchor's replacement, and runs its places: put adds markers,
    // or, with from, the slot's text from there (null: a line's prefix), and
    // keep the text from x to y as it is. A marker stands where the anchor
    // was, so a block that starts or ends with one starts or ends there: the
    // markers at the end at the anchor's end, the others at its start.
    const src = `s:${r.id}/${a.id}`
    let by = ''
    const runs = []
    const put = (s, from, n = s.length) => {
      by += s
      if (!map || !s) return
      if (from === undefined) runs.push({ len: s.length, marker: true })
      else runs.push({ len: s.length, src: from === null ? null : src, from: from ?? 0, n })
    }
    const keep = (x, y) => {
      by += text.slice(x, y)
      if (map) runs.push(...sub(map, x, y))
    }
    const attrs = `req=${quote(r.id)}${map ? ` slot=${quote(a.id)}` : ''}`
    const slotText = (slot.text ?? '').replace(/\s+$/, '')
    // With map, a change keeps what it encloses, as the old text.
    const was = map && a.kind === 'change'
    if (a.form === 'inline') {
      if (was) {
        put(':overlay[')
        if (a.inner) keep(a.inner.start, a.inner.end)
        put(`]{${attrs} kind=was}`)
      }
      inline(slotText, attrs, put)
    } else {
      if (a.kind === 'delete' || was) {
        // The enclosed blocks keep their place and their indentation.
        const source = text.slice(a.start, a.end)
        const open = source.indexOf('\n')
        const close = /\n[ \t>]*:{3,}[ \t]*$/.exec(source)
        put(`::overlay{${attrs} kind=${was ? 'was' : 'old'}}`)
        if (open >= 0) keep(a.start + open, close ? a.start + close.index : a.end)
        put(`\n${prefix}::overlay-end`)
        if (was) put(`\n${prefix}`)
      }
      if (a.kind !== 'delete') {
        // A blank line ends the slot text's last block (raw HTML runs to one)
        // before the end marker.
        put(`::overlay{${attrs} kind=new}\n${prefix}`)
        let at = 0
        for (const [i, l] of slotText.split('\n').entries()) {
          if (i) {
            put('\n', at - 1)
            put(l ? prefix : prefix.trimEnd(), null)
          }
          put(l, at)
          at += l.length + 1
        }
        put(`\n${prefix.trimEnd()}\n${prefix}::overlay-end`)
      }
    }
    if (map) {
      const [start, end] = [pointAt(map, a.start, 'start'), pointAt(map, a.end, 'end')]
      let last = runs.length
      while (last > 0 && runs[last - 1].marker) last--
      runs.forEach((run, i) => {
        if (run.marker) runs[i] = { len: run.len, ...(i < last ? start : end), n: 0 }
      })
      map.splice(0, map.length, ...sub(map, 0, a.start), ...runs, ...sub(map, a.end, text.length))
    }
    text = text.slice(0, a.start) + by + text.slice(a.end)
  }
  return text
}

// quote returns a directive's attribute value, quoted unless it needs not be.
const quote = (v) => /^[\w.-]+$/.test(v) ? v : `"${v.replace(/"/g, '&quot;')}"`

// inline puts text, put in a line by a request (attrs naming it), marked, with
// put(s, from?, n?) as place's: as one :overlay[…]{attrs}, with label's
// escapes, or, when a code span's brackets can't be balanced in one label, as
// one around each stretch between the code spans that hold a bracket, which
// stay outside, unmarked. When no such stretch holds any text, an empty
// :overlay[]{attrs} before the code spans still marks where the text went.
function inline (text, attrs, put) {
  const mark = (from, to, empty) => {
    if (from === to && !empty) return
    put(':overlay[')
    for (const [s, at, n] of label(text.slice(from, to))) put(s, from + at, n)
    put(`]{${attrs}}`)
  }
  if (label(text) !== undefined) return mark(0, text.length)
  const spans = codeSpans(text).filter(([start, end]) => /[[\]]/.test(text.slice(start, end)))
  let at = 0
  if (spans.reduce((n, [start, end]) => n + end - start, 0) === text.length) mark(0, 0, true)
  for (const [start, end] of spans) {
    mark(at, start)
    put(text.slice(start, end), start)
    at = end
  }
  mark(at, text.length)
}

// label returns text fit for a directive's label, whose end is the first ]
// that no [ before it partners, counting every bracket that no backslash
// escapes, in a code span too: a bracket with no partner, and a trailing
// backslash, written as a character reference (&#91; &#93; &#92;), which
// unmark turns back, as is the & of such a reference, or of &#38;, already in
// text outside a code span (&#38;), so unmark leaves it as written; undefined
// when a bracket with no partner is in a code span, where an escape would
// show. It returns the label in pieces, [s, at,
// n?]: s stands for the text at offset at (n characters of it, for a
// character reference).
function label (text) {
  const spans = codeSpans(text)
  const refs = new Set()
  const open = []
  for (let i = 0, s = 0; i < text.length; i++) {
    while (s < spans.length && spans[s][1] <= i) s++
    const code = s < spans.length && spans[s][0] <= i
    if (text[i] === '&') {
      if (!code && /^&#(38|9[123]);/.test(text.slice(i))) refs.add(i)
    } else if (text[i] === '\\') {
      if (i === text.length - 1) refs.add(i)
      else if ('[]\\'.includes(text[i + 1])) i++
    } else if (text[i] === '[') open.push({ i, code })
    else if (text[i] === ']') {
      if (open.length) open.pop()
      else if (code) return undefined
      else refs.add(i)
    }
  }
  for (const o of open) {
    if (o.code) return undefined
    refs.add(o.i)
  }
  const pieces = []
  let at = 0
  for (const i of [...refs].sort((x, y) => x - y)) {
    if (i > at) pieces.push([text.slice(at, i), at])
    pieces.push([`&#${text.charCodeAt(i)};`, i, 1])
    at = i + 1
  }
  if (at < text.length) pieces.push([text.slice(at), at])
  return pieces
}

// codeSpans returns the [start, end) of each code span in text, backticks
// and all.
function codeSpans (text) {
  const spans = []
  for (let i = 0; i < text.length; i++) {
    if (text[i] === '\\') i++
    else if (text[i] === '`') {
      let n = 1
      while (text[i + n] === '`') n++
      const close = new RegExp(`(?<!\`)\`{${n}}(?!\`)`, 'g')
      close.lastIndex = i + n
      const m = close.exec(text)
      if (m) {
        spans.push([i, m.index + n])
        i = m.index + n - 1
      } else i += n - 1
    }
  }
  return spans
}

// unmark returns marked text without its markers: the blocks marked removed
// and the text a change replaces go, and the text marked new stays, with the
// character references label writes (&#91; &#93; &#92; &#38;) turned back.
export function unmark (text) {
  if (!text.includes(':overlay')) return text
  const cuts = []
  const refs = new Map()
  const open = []
  walk(parsePage(text), (node) => {
    const { start, end } = node.position ?? {}
    if (node.type === 'textDirective' && node.name === 'overlay') {
      if (node.attributes?.kind === 'was') {
        cuts.push([start.offset, end.offset])
        return SKIP
      }
      const kids = node.children.filter((c) => c.position)
      if (!kids.length) cuts.push([start.offset, end.offset])
      else cuts.push([start.offset, kids[0].position.start.offset], [kids.at(-1).position.end.offset, end.offset])
      walk(node, (t) => {
        if (t.type !== 'text') return
        const from = t.position.start.offset
        for (const m of text.slice(from, t.position.end.offset).matchAll(/&#(38|9[123]);/g)) refs.set(from + m.index, m)
      })
    } else if (node.type === 'leafDirective' && node.name === 'overlay') {
      open.push({ start: start.offset, end: end.offset, kind: node.attributes?.kind })
    } else if (node.type === 'leafDirective' && node.name === 'overlay-end') {
      const o = open.pop()
      if (o?.kind === 'old') cuts.push([o.start, end.offset])
      // The line break and prefix place puts before the new text go too.
      else if (o?.kind === 'was') cuts.push([o.start, end.offset + /^(\n[ \t>]*)?/.exec(text.slice(end.offset))[0].length])
      else {
        if (o) cuts.push([o.start, o.end])
        // The blank line place puts before the end marker goes with it.
        const line = text.lastIndexOf('\n', start.offset - 1)
        const blank = text.lastIndexOf('\n', line - 1)
        const lead = text.slice(line + 1, start.offset)
        const from = line > 0 && text.slice(blank + 1, line) === lead.trimEnd() ? blank : start.offset
        cuts.push([from, end.offset])
      }
    }
  })
  for (const [at, m] of refs) cuts.push([at, at + m[0].length, String.fromCharCode(Number(m[1]))])
  cuts.sort((x, y) => x[0] - y[0])
  let out = ''
  let at = 0
  for (const [from, to, put = ''] of cuts) {
    if (from > at) out += text.slice(at, from)
    if (from >= at) out += put
    at = Math.max(at, to)
  }
  return out + text.slice(at)
}
