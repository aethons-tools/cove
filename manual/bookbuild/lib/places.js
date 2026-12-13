// Places: where the text of a page with requests applied comes from
// (book-build.md, "Rendering a page"). A map is a list of runs that covers
// the text in order, each {len, src, from, n}: len characters of the text,
// from offset `from` of src, 'p' (the page's own source) or 's:<req>/<slot>'
// (a slot's text), or null for the markers requests/overlay.js writes. n is
// how many characters of src the run stands for: len but for a character
// reference that stands for one.

// identity is the map of a page's own text.
export const identity = (text) => [{ len: text.length, src: 'p', from: 0, n: text.length }]

// sub returns the runs of map for the text from x to y.
export function sub (map, x, y) {
  const out = []
  let at = 0
  for (const r of map) {
    const a = Math.max(x, at)
    const b = Math.min(y, at + r.len)
    if (a < b) out.push(clip(r, a - at, b - at))
    at += r.len
    if (at >= y) break
  }
  return out
}

// clip returns the part of run r from a to b. A part of a character
// reference stands for nothing, at the place of its character's end.
function clip (r, a, b) {
  if (r.n === r.len) return { ...r, len: b - a, from: r.from + a, n: b - a }
  const whole = a === 0 && b === r.len
  return { ...r, len: b - a, from: r.from + (a ? r.n : 0), n: whole ? r.n : 0 }
}

// lookup returns the place of the text from start to end, `<src>:<from>-<to>`:
// in the src of its first run that has one, from its start to the end of its
// last run in that src; undefined when it is all markers.
export function lookup (map, start, end) {
  let src, from, to
  let at = 0
  for (const r of map) {
    const a = Math.max(start, at)
    const b = Math.min(end, at + r.len)
    if (r.src && a < b) {
      if (src === undefined) {
        src = r.src
        from = edge(r, a - at)
      }
      if (r.src === src) to = edge(r, b - at)
    }
    at += r.len
    if (at >= end) break
  }
  return src && `${src}:${from}-${to}`
}

const edge = (r, i) => r.from + Math.min(i, r.n)

// pointAt returns {src, from}, the place of offset i of the text: of the
// start of the character there, or, with side 'end', of the end of the one
// before it.
export function pointAt (map, i, side) {
  const c = side === 'end' ? i - 1 : i
  let at = 0
  for (const r of map) {
    if (c < at + r.len) return { src: r.src, from: edge(r, i - at) }
    at += r.len
  }
  return { src: null, from: 0 }
}

// slotEnd returns the end of the text of slot src ('s:<req>/<slot>') that map
// holds: 0 when it holds none.
export function slotEnd (map, src) {
  let end = 0
  for (const r of map ?? []) if (r.src === src) end = Math.max(end, r.from + r.n)
  return end
}
