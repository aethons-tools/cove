// requests/apply.js: Apply and Remove, the request commands that land a
// request in the books or drop it (metafore-requests.md in the architecture
// book, after the book-as-home design's §6 "Metafore"). Both edit text only:
// every byte outside the anchors they take out and the slots they put in
// stays as it was, but for a block anchor's lines, which go with it, and the
// blank lines that keep blocks apart where it was.
import fs from 'node:fs'
import path from 'node:path'
import YAML from 'yaml'
import { BOOKS, REQUESTS, REQUEST_YML, model } from './model.js'

// Refusal is the error Apply and Remove throw when they won't take a request;
// reasons says why, one entry per reason. Nothing on disk has changed.
export class Refusal extends Error {
  constructor (command, id, reasons) {
    super(`${command} ${id}: refused: ${reasons.join('; ')}`)
    this.name = 'Refusal'
    this.reasons = reasons
  }
}

// apply lands request id in the repository at root: it puts each slot's text
// in place of its anchor, deletes what an mf-delete encloses, removes the
// pages in removes, copies the request's new files into the books, strips its
// anchors in other requests' slot text, and deletes its directory. A standing
// request keeps its directory, with no slots, removes or new files left. It
// refuses a request that isn't ready (in conflict, stale, after an open
// request, with a slot with no anchor, not after a request whose slot text
// holds its anchors, or with format errors), or whose new file is already in
// the books or needs a folder where the books hold a file, so that it fails
// before it writes. It returns the paths, relative to root, it wrote and
// deleted.
export function apply (root, id) {
  const m = model(root)
  const r = m.requests.get(id)
  if (!r) throw new Refusal('apply', id, [missing(m, id)])
  const reasons = notReady(m, id)
  for (const p of r.files) {
    if (fs.existsSync(path.join(root, BOOKS, p)) && !r.removes.has(p)) reasons.push(`its new file ${p} is already in the books`)
    for (let d = path.posix.dirname(p); d !== '.'; d = path.posix.dirname(d)) {
      const full = path.join(root, BOOKS, d)
      if (fs.existsSync(full) && !fs.statSync(full).isDirectory() && !r.removes.has(d)) reasons.push(`its new file ${p} needs a folder where the books have a file, ${d}`)
    }
  }
  if (reasons.length) throw new Refusal('apply', id, reasons)

  // A page it removes isn't edited first.
  const own = m.anchors.filter((a) => a.req === id && a.place.req !== id && !r.removes.has(a.place.page))
  const edits = editsByPlace(own, (a) => {
    if (a.place.req) return stripEdits(placeText(m, a.place), a)
    return putEdits(m.pages.get(a.place.page), a, r.slots.get(a.id))
  })
  const out = { written: [], deleted: [] }
  writeEdits(root, m, edits, out)
  for (const p of r.removes.keys()) {
    fs.rmSync(path.join(root, BOOKS, p))
    out.deleted.push(`${BOOKS}/${p}`)
  }
  const dir = path.join(root, REQUESTS, id)
  for (const p of r.files) {
    fs.mkdirSync(path.dirname(path.join(root, BOOKS, p)), { recursive: true })
    fs.copyFileSync(path.join(dir, p), path.join(root, BOOKS, p))
    out.written.push(`${BOOKS}/${p}`)
  }
  if (!r.standing) {
    fs.rmSync(dir, { recursive: true })
    out.deleted.push(`${REQUESTS}/${id}`)
    return out
  }
  for (const p of r.files) {
    fs.rmSync(path.join(dir, p))
    out.deleted.push(`${REQUESTS}/${id}/${p}`)
    pruneEmpty(dir, path.dirname(p))
  }
  const yml = path.join(dir, REQUEST_YML)
  const text = fs.readFileSync(yml, 'utf8')
  const emptied = emptyFields(text, ['removes', 'slots'])
  if (emptied !== text) {
    fs.writeFileSync(yml, emptied)
    out.written.push(`${REQUESTS}/${id}/${REQUEST_YML}`)
  }
  return out
}

// remove drops request id from the repository at root: it strips its anchors
// wherever they are, keeping the as-is text they enclose, and deletes its
// directory. It refuses a request that another request lists in after, since
// that request's anchors are in its slot text. A request whose request.yml
// isn't readable can still be removed. It returns the paths, relative to
// root, it wrote and deleted.
export function remove (root, id) {
  const m = model(root)
  if (!m.requests.has(id) && !m.broken.has(id)) throw new Refusal('remove', id, [missing(m, id)])
  const later = [...m.requests.values()].filter((q) => q.after.includes(id)).map((q) => q.id)
  if (later.length) throw new Refusal('remove', id, [`${later.join(', ')} ${later.length > 1 ? 'are' : 'is'} after it`])

  const own = m.anchors.filter((a) => a.req === id && a.place.req !== id)
  const edits = editsByPlace(own, (a) => stripEdits(placeText(m, a.place), a))
  const out = { written: [], deleted: [] }
  writeEdits(root, m, edits, out)
  fs.rmSync(path.join(root, REQUESTS, id), { recursive: true })
  out.deleted.push(`${REQUESTS}/${id}`)
  return out
}

// missing says why there's no request id to take.
const missing = (m, id) => m.broken.has(id)
  ? `its ${REQUEST_YML} can't be read`
  : `there's no request ${id} in ${REQUESTS}`

// notReady lists why Apply may not take request id, from its state.
function notReady (m, id) {
  const s = m.states.get(id)
  const reasons = []
  const errors = m.problems.filter((p) => p.level === 'error' && p.req === id)
  if (errors.length) reasons.push(`it has format errors: ${errors.map((p) => p.message).join(', ')}`)
  if (s.conflicts.length) reasons.push(`it's in conflict with ${s.conflicts.join(', ')}`)
  for (const x of s.stale) {
    if (x.slot) reasons.push(`slot ${x.slot} is stale: the text its anchor encloses has changed`)
    else reasons.push(`the page it removes, ${x.page}, ${x.actual ? 'has changed' : 'isn\'t there'}`)
  }
  if (s.blockedBy.length) reasons.push(`it's after ${s.blockedBy.join(', ')}, still open`)
  if (s.unanchored.length) reasons.push(`its slot${s.unanchored.length > 1 ? 's' : ''} ${s.unanchored.join(', ')} ${s.unanchored.length > 1 ? 'have' : 'has'} no anchor`)
  if (s.notAfter.length) reasons.push(`its anchors are in ${s.notAfter.join(', ')}'s slot text, but it isn't after ${s.notAfter.length > 1 ? 'them' : 'it'}`)
  return reasons
}

// placeText returns the text an anchor's place names: a page, or a slot's text.
const placeText = (m, place) => place.page !== undefined ? m.pages.get(place.page) : m.requests.get(place.req).slots.get(place.slot).text

// editsByPlace groups the edits fn makes for each anchor by its place, keyed
// by the page, or by the request and slot.
function editsByPlace (anchors, fn) {
  const byPlace = new Map()
  for (const a of anchors) {
    const key = a.place.page !== undefined ? `page\0${a.place.page}` : `slot\0${a.place.req}\0${a.place.slot}`
    if (!byPlace.has(key)) byPlace.set(key, { place: a.place, edits: [] })
    byPlace.get(key).edits.push(...fn(a))
  }
  return [...byPlace.values()]
}

// An edit is [from, to, text]: replace text's span from..to with text.

// stripEdits returns the edits that strip anchor a from text: a change or
// delete loses its markup and keeps what it encloses, and an insert goes.
// A block anchor's markup goes with its lines, and so does an inline
// insert's, which leaves its paragraph whole.
function stripEdits (text, a) {
  const from = lineStart(text, a.start)
  const lead = text.slice(from, a.start)
  // Inside another request's anchor in a block quote, the quote's markers
  // count in that anchor's hash: strip only the markup, as the hash does.
  if (a.within.length && lead.includes('>')) {
    if (!a.inner) return [[/^[ \t>]*$/.test(lead) ? from + lead.trimEnd().length : a.start, a.end, '']]
    return [[a.start, a.inner.start, ''], [a.inner.end, a.end, '']]
  }
  if (!a.inner) return [blockEdit(text, a.start, a.end, '', a.form !== 'inline')]
  if (a.form === 'inline') return [[a.start, a.inner.start, ''], [a.inner.end, a.end, '']]
  // A container's opening is its first line, and its closing fence its last.
  const open = lineEnd(text, a.start)
  const close = lineStart(text, a.end) + lineText(text, lineStart(text, a.end)).match(/^[ \t>]*/)[0].length
  return [
    open < a.inner.start && alone(text, a.start, open) ? blockEdit(text, a.start, open, '') : [a.start, a.inner.start, ''],
    close > a.inner.end && /^:+$/.test(text.slice(close, a.end)) ? blockEdit(text, close, a.end, '') : [a.inner.end, a.end, '']
  ]
}

// putEdits returns the edit that puts slot's text in place of anchor a in
// text: a change's or an insert's text replaces the anchor, and a delete goes
// with what it encloses. Text put on several lines keeps the indentation and
// block quote markers of the anchor's line.
function putEdits (text, a, slot) {
  if (a.kind === 'delete') return [blockEdit(text, a.start, a.end, '')]
  const put = slot.text.replace(/\n+$/, '')
  if (a.form === 'inline') return [[a.start, a.end, indent(put, text.slice(lineStart(text, a.start), a.start).match(/^[ \t>]*/)[0], eolOf(text))]]
  return [blockEdit(text, a.start, a.end, put)]
}

// blockEdit returns the edit that puts blocks, put, in place of the span
// start..end of text, or cuts the span when put is empty. When the span is
// alone on its lines, the lines go with it, and, unless apart is false, a
// blank line goes in wherever the lines on either side would otherwise run
// together into one paragraph.
function blockEdit (text, start, end, put, apart = true) {
  const from = lineStart(text, start)
  const to = lineEnd(text, end)
  const lead = text.slice(from, start)
  const pad = lead.replace(/[^\s>]/g, ' ')
  const eol = eolOf(text)
  if (!alone(text, start, end, !put)) return [start, end, indent(put, pad, eol)]
  const blank = pad.replace(/[^>]+$/, '') + eol
  const above = from > 0 ? lineText(text, lineStart(text, from - 1)) : null
  const below = to < text.length ? lineText(text, to + 1) : null
  const next = to < text.length ? to + 1 : to
  const listed = itemAbove(text, from)
  if (!put) return [from, next, apart && above !== null && below !== null && runTogether(above, below, listed) ? blank : '']
  const lines = put.split('\n')
  const withPut = text.slice(0, from) + put + '\n'
  return [from, next,
    (above !== null && runTogether(above, lines[0], listed) ? blank : '') +
    lead + indent(put, pad, eol) + (next > to ? eol : '') +
    (below !== null && runTogether(lines.at(-1), below, itemAbove(withPut, withPut.length)) ? blank : '')]
}

// alone says whether nothing but indentation and block quote markers shares
// the lines of text's span start..end; with item, a list item's marker may
// too, when what the span cuts is all the item holds: no line below is
// indented into the item, to its column.
function alone (text, start, end, item = false) {
  const lead = text.slice(lineStart(text, start), start)
  if (!/^[ \t]*\r?$/.test(text.slice(end, lineEnd(text, end)))) return false
  if (/^[ \t>]*$/.test(lead)) return true
  if (!item || !/^([-*+]|\d{1,9}[.)])[ \t]+$/.test(lead.replace(/^[ \t>]*/, ''))) return false
  for (let s = lineEnd(text, end) + 1; s < text.length; s = lineEnd(text, s) + 1) {
    const l = lineText(text, s)
    if (l.replace(/^[ \t>]*/, '') === '') continue
    return column(l.match(lead.includes('>') ? /^[ \t>]*/ : /^[ \t]*/)[0]) < column(lead)
  }
  return true
}

// column returns the column that s, from the start of a line, ends at, with
// tabs expanded to stops of 4, as CommonMark takes them.
const column = (s) => {
  let c = 0
  for (const ch of s) c = ch === '\t' ? c + 4 - (c % 4) : c + 1
  return c
}

// itemAbove says whether the paragraph that ends just before offset at in
// text is in a list item: one of its lines starts one.
function itemAbove (text, at) {
  for (let s = at; s > 0;) {
    s = lineStart(text, s - 1)
    const l = lineText(text, s).replace(/^[ \t>]*/, '')
    if (l === '') return false
    if (LIST_ITEM.test(l)) return true
  }
  return false
}

// LIST_ITEM matches a line that starts a list item.
const LIST_ITEM = /^([-*+]|\d{1,9}[.)])([ \t]|$)/

// runTogether says whether line below, put right after line above, would
// join it in one paragraph: both hold text, and below doesn't start a list
// item, which a blank line between would make loose. A list item interrupts
// a paragraph only when it isn't empty and, if it's ordered, starts at 1; any
// item follows a paragraph in another (listed).
const runTogether = (above, below, listed) => {
  const [x, y] = [above, below].map((l) => l.replace(/^[ \t>]*/, ''))
  if (x === '' || y === '') return false
  if (listed && LIST_ITEM.test(y)) return false
  return !/^([-*+]|1[.)])[ \t]+\S/.test(y)
}

const lineStart = (text, at) => text.lastIndexOf('\n', at - 1) + 1

// lineEnd returns the offset of the newline that ends at's line, or text's
// length on its last line.
const lineEnd = (text, at) => {
  const i = text.indexOf('\n', at)
  return i === -1 ? text.length : i
}

// lineText returns the line that starts at from, without its line ending.
const lineText = (text, from) => text.slice(from, lineEnd(text, from)).replace(/\r$/, '')

// eolOf returns text's line ending, which the text put in it takes.
const eolOf = (text) => text.includes('\r\n') ? '\r\n' : '\n'

// indent puts prefix before each of text's lines but the first, trimmed on
// a blank line, and ends each line with eol.
const indent = (text, prefix, eol = '\n') => text.split('\n').map((l, i) => i === 0 ? l : l ? prefix + l : prefix.trimEnd()).join(eol)

// splice makes edits to text. Cuts (edits that put no text but a blank line)
// may overlap, as when an anchor is nested in another of its request, and an
// overlapping cut's blank line is dropped; edits that put text may not.
function splice (text, edits) {
  const sorted = [...edits].sort((x, y) => x[0] - y[0] || x[1] - y[1])
  let out = ''
  let at = 0
  for (let [from, to, put] of sorted) {
    if (from < at && /[^\s>]/.test(put)) throw new Error(`overlapping edits at offset ${from}`)
    if (from < at) put = ''
    if (from > at) out += text.slice(at, from)
    out += put
    at = Math.max(at, to)
  }
  return out + text.slice(at)
}

// writeEdits makes each place's edits on disk: in a page, or in a slot's text
// in its request's request.yml, and adds the files it writes to out.written.
function writeEdits (root, m, edits, out) {
  const ymls = new Map()
  for (const { place, edits: e } of edits) {
    if (place.page !== undefined) {
      const file = path.join(root, BOOKS, place.page)
      fs.writeFileSync(file, splice(m.pages.get(place.page), e))
      out.written.push(`${BOOKS}/${place.page}`)
      continue
    }
    if (!ymls.has(place.req)) ymls.set(place.req, [])
    ymls.get(place.req).push({ slot: place.slot, edits: e })
  }
  for (const [req, slots] of ymls) {
    const file = path.join(root, REQUESTS, req, REQUEST_YML)
    fs.writeFileSync(file, editSlots(fs.readFileSync(file, 'utf8'), m.requests.get(req), slots))
    out.written.push(`${REQUESTS}/${req}/${REQUEST_YML}`)
  }
}

// editSlots makes edits to slots' texts in a request.yml's source, src, and
// returns the new source. A literal block, or a scalar its source spells
// verbatim, is edited in place, its edits mapped to the source; any other
// scalar is written anew, as a double-quoted string.
function editSlots (src, request, slots) {
  const doc = YAML.parseDocument(src)
  const nodes = new Map()
  for (const pair of doc.get('slots', true)?.items ?? []) nodes.set(String(pair.key.value), pair.value.get('text', true))
  const edits = []
  for (const { slot, edits: e } of slots) {
    const node = nodes.get(slot)
    const value = request.slots.get(slot).text
    const offsets = sourceOffsets(src, node, value)
    if (offsets) {
      for (const [from, to, put] of e) {
        // A literal block's edit of whole lines takes their indentation with
        // them, and indents the lines it puts.
        if (node.type === 'BLOCK_LITERAL' && lineStart(value, from) === from && lineStart(value, to) === to) {
          const width = offsets[from] - lineStart(src, offsets[from])
          edits.push([lineStart(src, offsets[from]), lineStart(src, offsets[to]), put.replace(/^(?=[^\n])/gm, ' '.repeat(width))])
        } else if (node.type === 'BLOCK_LITERAL' && from > 0 && lineStart(value, from) === from && to === value.length && !put) {
          // A cut of the last lines of a literal block with no final newline
          // (|-) takes the newline before them.
          edits.push([lineStart(src, offsets[from]) - 1, offsets[to], ''])
        } else edits.push([offsets[from], offsets[to], put])
      }
    } else {
      // A value with no final newline keeps none.
      const v = splice(value, e)
      edits.push([node.range[0], node.range[1], JSON.stringify(value.endsWith('\n') ? v : v.replace(/\n+$/, '')) + src.slice(node.range[0], node.range[1]).match(/\n*$/)[0]])
    }
  }
  return splice(src, edits)
}

// sourceOffsets maps each offset in a scalar's value, and the one past its
// end, to its offset in src; null when the scalar isn't one whose value it can
// map (a block literal, or a plain or quoted scalar its source spells
// verbatim).
function sourceOffsets (src, node, value) {
  const [start, end] = node.range
  const offsets = []
  if (node.type !== 'BLOCK_LITERAL') {
    const q = node.type === 'PLAIN' ? 0 : 1
    if (src.slice(start + q, end - q) !== value) return null
    for (let i = 0; i <= value.length; i++) offsets.push(start + q + i)
    return offsets
  }
  // The content lines follow the header; their indentation is the first
  // non-blank one's.
  const body = src.indexOf('\n', start) + 1
  const lines = src.slice(body, end).split('\n')
  const width = lines.find((l) => l.trim())?.match(/^ */)[0].length ?? 0
  let built = ''
  let at = body
  for (const line of lines) {
    const from = line.length > width ? width : line.length
    for (let i = from; i < line.length; i++) offsets.push(at + i)
    offsets.push(at + line.length)
    built += line.slice(from) + '\n'
    at += line.length + 1
  }
  offsets.push(end)
  if (!built.startsWith(value) || /[^\n]/.test(built.slice(value.length))) return null
  return offsets.slice(0, value.length + 1)
}

// emptyFields writes each of fields that a request.yml's source, src, holds
// anew as an empty mapping, with the comments in it, leaving the rest of the
// source as it was.
function emptyFields (src, fields) {
  const doc = YAML.parseDocument(src)
  const edits = []
  for (const pair of doc.contents.items) {
    if (!fields.includes(pair.key.value) || !pair.value) continue
    let end = pair.value.range[1]
    if (src[end - 1] !== '\n') end = src.indexOf('\n', end) === -1 ? src.length : src.indexOf('\n', end) + 1
    // Comments indented under the field are the field's, and go with it.
    for (let c; (c = src.slice(end).match(/^(?:[ \t]*\r?\n)*[ \t]+#[^\n]*(?:\n|$)/));) end += c[0].length
    edits.push([pair.key.range[0], end, `${pair.key.value}: {}\n`])
  }
  return splice(src, edits)
}

// pruneEmpty removes rel, under dir, and its parents up to dir while they're
// empty.
function pruneEmpty (dir, rel) {
  for (let d = rel; d && d !== '.'; d = path.dirname(d)) {
    const full = path.join(dir, d)
    if (fs.readdirSync(full).length) return
    fs.rmdirSync(full)
  }
}
