// Places on the rendered page (manual-specboard.md, "The rendered page"):
// each rendered block and text says where its text comes from, in
// data-place, as the book build's places write it: `p:<from>-<to>`, offsets
// in the page's own source, or `s:<req>/<slot>:<from>-<to>`, offsets in a
// slot's text. These turn a click, the caret or a selection on the page into
// a place, and a place back into the page. They stand alone, with no DOM, so
// test/places.test.js runs them.

// parsePlace reads a data-place: {src, from, to}, or null.
export function parsePlace (value) {
  const m = /^(p|s:[^:]+):(\d+)-(\d+)$/.exec(value ?? '')
  return m ? { src: m[1], from: Number(m[2]), to: Number(m[3]) } : null
}

// slotOf reads a slot's src, s:<req>/<slot>: {req, slot}, or null.
export function slotOf (src) {
  const m = /^s:([^/]+)\/(.+)$/.exec(src ?? '')
  return m ? { req: m[1], slot: m[2] } : null
}

// sourceOffset is the offset in source of offset k of text, the rendered
// text of a node whose place is from-to in source. Where the rendered text
// is the source's own, it is from + k; where markup the render dropped sits
// between (emphasis, an escape, an anchor of a request not applied), each
// character of text is matched to the next one like it in the source.
export function sourceOffset (text, k, source, from, to) {
  if (k <= 0) return from
  if (k >= text.length) return to
  if (to - from === text.length || source == null) return Math.min(from + k, to)
  let j = from
  for (let i = 0; i < k; i++) {
    const at = source.indexOf(text[i], j)
    if (at < 0 || at >= to) return Math.min(from + k, to)
    j = at + 1
  }
  return j
}

// textOffset is sourceOffset turned round: the offset in text of offset off
// of the source, for showing a place (someone's selection) on the page.
export function textOffset (text, off, source, from, to) {
  if (off <= from) return 0
  if (off >= to) return text.length
  if (to - from === text.length || source == null) return Math.min(off - from, text.length)
  let j = from
  for (let i = 0; i < text.length; i++) {
    const at = source.indexOf(text[i], j)
    if (at < 0 || at >= to || at >= off) return i
    j = at + 1
  }
  return text.length
}

// lineOf is the line (1-based) of offset off of text.
export function lineOf (text, off) {
  let line = 1
  for (let i = 0; i < Math.min(off, text.length); i++) if (text[i] === '\n') line++
  return line
}

// pairMarks groups the marks of the render with the request applied by
// their slot's place: marks is [{tag: 'ins' | 'del', place, req}], and each
// group {place, req, kind, ins: [index], del: [index]} is a change (an <ins>
// and a <del> of one slot), an insert (an <ins> alone) or a delete (a <del>
// alone).
export function pairMarks (marks) {
  const groups = new Map()
  marks.forEach((m, i) => {
    const key = slotKey(m.place)
    if (!key) return
    if (!groups.has(key)) groups.set(key, { place: key, req: m.req, ins: [], del: [] })
    groups.get(key)[m.tag].push(i)
  })
  for (const g of groups.values()) g.kind = g.ins.length && g.del.length ? 'change' : g.ins.length ? 'insert' : 'delete'
  return [...groups.values()]
}

// slotKey is the src of a slot's place, without its offsets: s:<req>/<slot>.
const slotKey = (value) => {
  const p = parsePlace(value)
  return p && p.src.startsWith('s:') ? p.src : null
}

// around is what a change's span holds as the page rendered, with a little
// of the text on either side: {before, text, after}. The server places the
// change only where the text holds it still (holds), so a change made on an
// older render never lands on other text.
const AROUND = 24
export function around (text, start, end) {
  return { before: text.slice(Math.max(0, start - AROUND), start), text: text.slice(start, end), after: text.slice(end, end + AROUND) }
}

// holds says whether text holds what around saw, at start-end: before and
// after as long as around takes them there, so a caller can't skip the check
// by sending them empty.
export function holds (text, start, end, { before, text: span, after }) {
  return before.length === Math.min(AROUND, start) && after.length === Math.min(AROUND, Math.max(text.length - end, 0)) &&
    text.slice(start - before.length, start) === before &&
    text.slice(start, end) === span && text.slice(end, end + after.length) === after
}
