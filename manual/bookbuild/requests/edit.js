// requests/edit.js: the request writer (metafore-requests.md in the
// architecture book, "The writer"). It writes a request.yml, and places,
// drops and re-hashes anchors, for the spec whiteboard and any other tool that
// writes a request. Each function takes text and returns text: it reads and
// writes no file. What it writes has no format error that analyze finds;
// where the format doesn't allow an edit, it throws a Refusal that says why.
import YAML from 'yaml'
import { parsePage, walk } from '../lib/tree.js'
import { Refusal } from './apply.js'
import { enclosedHash, findAnchors, hash, parseRequest } from './model.js'

export { Refusal }

// newRequest returns the text of a request.yml with title and changelog, and
// no slots.
export const newRequest = ({ title, changelog }) => writeRequest({ title, changelog })

// writeRequest returns the text of a request.yml for request, in
// parseRequest's shape: its fields in the format's order, standing and after
// only when they aren't the defaults, removes and slots only when they hold
// something, the slots by id, and each slot's text as a literal block, or in
// double quotes where a literal block can't hold it. It refuses a request
// whose text parseRequest would find a problem in, or would read otherwise.
export function writeRequest (request) {
  const fields = new Map([['title', request.title], ['changelog', request.changelog]])
  if (request.standing) fields.set('standing', true)
  if (request.after?.length) fields.set('after', [...request.after])
  if (request.removes?.size) fields.set('removes', new Map([...request.removes].sort(byKey)))
  if (request.slots?.size) {
    const slots = new Map()
    for (const id of [...request.slots.keys()].map(String).sort(bySlot)) {
      const s = request.slots.get(id) ?? request.slots.get(Number(id))
      const slot = {}
      if (s.anchored !== undefined) slot.anchored = s.anchored
      if (s.text !== undefined) slot.text = s.text
      // A slot id that is a number is written as one, 1: as the format shows.
      slots.set(/^(0|[1-9]\d{0,14})$/.test(id) ? Number(id) : id, slot)
    }
    fields.set('slots', slots)
  }
  const id = request.id ?? 'request'
  const doc = new YAML.Document(fields)
  const texts = (doc.get('slots', true)?.items ?? []).map((pair) => [String(pair.key.value), pair.value.get('text', true)])
  for (const [, text] of texts) if (text) text.type = 'BLOCK_LITERAL'
  let out = doc.toString({ lineWidth: 0 })
  // A literal block can't hold some text, such as lines of only spaces: that
  // slot's text is written in double quotes instead.
  const read = parseRequest(id, out).request
  for (const [slot, text] of texts) if (text && read?.slots.get(slot)?.text !== text.value) text.type = 'QUOTE_DOUBLE'
  out = doc.toString({ lineWidth: 0 })
  const { request: back, problems } = parseRequest(id, out)
  if (problems.length) throw new Refusal('writeRequest', id, problems.map((p) => p.message))
  const differs = differences(fields, back)
  if (differs.length) throw new Refusal('writeRequest', id, differs.map((f) => `${f} doesn't read back as it was given`))
  return out
}

// differences returns the fields of request.yml, as fields holds them, that
// back, the request parseRequest read, holds otherwise.
function differences (fields, back) {
  const same = (x, y) => JSON.stringify(x) === JSON.stringify(y)
  const out = []
  for (const f of ['title', 'changelog', 'standing', 'after']) {
    if (!same(fields.get(f) ?? (f === 'standing' ? false : f === 'after' ? [] : undefined), back[f])) out.push(f)
  }
  if (!same([...(fields.get('removes') ?? [])], [...back.removes])) out.push('removes')
  for (const [slot, value] of fields.get('slots') ?? []) {
    const got = back.slots.get(String(slot))
    if (got?.anchored !== value.anchored || got?.text !== value.text) out.push(`slot ${slot}`)
  }
  return out
}

// nextSlot returns the id of a new slot in request: one more than its highest
// slot id that is a number, or 1.
export function nextSlot (request) {
  let max = 0
  for (const id of request.slots?.keys() ?? []) if (/^\d+$/.test(String(id))) max = Math.max(max, Number(id))
  return String(max + 1)
}

const KINDS = ['change', 'insert', 'delete']
// TEXT_BLOCKS are the blocks whose children are a line of text, where an
// anchor takes the inline form.
const TEXT_BLOCKS = new Set(['paragraph', 'heading', 'defListTerm'])

// placeAnchor places an anchor of req's slot, of kind (change, insert or
// delete), in text (a page or a slot's text) on the span from start to end,
// or, for an insert, at start. It returns {text, anchored, form}: the text
// with the anchor, the hash of what a change or a delete encloses (undefined
// for an insert), and the anchor's form. A span within one line of text (a
// paragraph, a heading or a term) takes the inline form, widened so that it
// cuts no emphasis, link or other inline markup; a span across blocks takes a
// container around the whole top-level blocks it touches, and so does a
// delete. An insert between top-level blocks is a leaf. A container's fence
// is longer than any colon fence it holds, and a blank line goes before and
// after each fence and leaf where there isn't one; the text's line ending,
// \n or \r\n, is kept. It refuses a span in front matter, a table or
// code, across part of an anchor, or inside or around an anchor, of another
// request or of req itself, and an insert inside inline markup.
export function placeAnchor (text, { req, slot, kind, start, end = start }) {
  slot = String(slot)
  const refuse = (why) => { throw new Refusal('placeAnchor', `${req} slot ${slot}`, [why]) }
  if (!req || !slot) refuse('it needs a req and a slot')
  if (!KINDS.includes(kind)) refuse(`kind must be one of ${KINDS.join(', ')}, not ${kind}`)
  if (kind === 'insert') end = start
  if (!(Number.isInteger(start) && Number.isInteger(end) && start >= 0 && start <= end && end <= text.length)) {
    refuse(`the span ${start}-${end} isn't in the text, 0-${text.length}`)
  }
  if (kind !== 'insert' && start === end) refuse(`${article(kind)} ${kind} needs text to enclose, and the span is empty`)

  const tree = parsePage(text)
  const found = findAnchors(text)
  const { anchors } = found
  if (anchors.some((a) => a.req === req && a.id === slot)) refuse(`${req} already has an anchor for slot ${slot}`)
  const strictly = (n, x) => off(n).start < x && x < off(n).end
  const ends = kind === 'insert' ? [start] : [start, end]

  const front = tree.children.find((n) => n.type === 'yaml')
  if (front && start < off(front).end) refuse('it\'s in the front matter')
  let inTable = false
  let inCode = false
  walk(tree, (n) => {
    if (!ends.some((x) => strictly(n, x))) return
    if (n.type === 'table') inTable = true
    if (n.type === 'code' || n.type === 'inlineCode') inCode = true
  })
  if (inTable) refuse('it\'s in a table')
  if (inCode) refuse('it\'s in code')
  for (const a of anchors) refuseAnchor(refuse, req, a, start, end)

  let put
  let form
  let span
  const block = textBlock(tree, start, end)
  if (kind !== 'delete' && block) {
    // Within one line of text: inline.
    span = kind === 'insert' ? { start, end } : widen(block, start, end)
    for (const a of anchors) refuseAnchor(refuse, req, a, span.start, span.end)
    const attrs = attributes(req, slot)
    const markup = kind === 'insert' ? `:mf-insert${attrs}` : `:mf-change[${text.slice(span.start, span.end)}]${attrs}`
    put = text.slice(0, span.start) + markup + text.slice(span.end)
    form = 'inline'
  } else if (kind === 'insert') {
    const top = tree.children.find((n) => strictly(n, start))
    if (top) refuse('an insert goes in a line of text, or between the top-level blocks')
    put = placeLeaf(text, tree, start, `::mf-insert${attributes(req, slot)}`)
    form = 'leaf'
  } else {
    const touched = tree.children.filter((n) => n.type !== 'yaml' && off(n).start < end && off(n).end > start)
    if (!touched.length) refuse('the span holds no block, only blank lines')
    span = { start: lineStart(text, off(touched[0]).start), end: lineEnd(text, off(touched.at(-1)).end) }
    for (const a of anchors) refuseAnchor(refuse, req, a, span.start, span.end)
    put = placeContainer(text, span, `mf-${kind}${attributes(req, slot)}`)
    form = 'container'
  }

  // Read back what was written: the anchor, and nothing else, has changed.
  const after = findAnchors(put)
  const ours = after.anchors.filter((a) => a.req === req && a.id === slot)
  const a = ours[0]
  // The page reads as it did, too: with the anchor taken out, its tree is the
  // one it was. A point inside a link, emphasis, an entity or HTML breaks it.
  const ourNode = (n) => n.name?.startsWith('mf-') && n.attributes?.req === req && n.attributes?.id === slot
  const holds = ours.length === 1 && a.kind === kind && a.form === form && !a.within.length &&
    after.anchors.length === anchors.length + 1 && after.problems.length === found.problems.length &&
    (kind === 'insert' || enclosedHash(put, after.anchors, a) === hash(text.slice(span.start, span.end))) &&
    shape(parsePage(put), ourNode) === shape(tree, () => false)
  if (!holds) {
    // After a :, the anchor's own : would make it ::mf-insert, no directive:
    // so when the same insert before that : holds, that is why.
    if (kind === 'insert' && form === 'inline' && text[start - 1] === ':' && places(text, { req, slot, kind, start: start - 1 })) {
      refuse('it\'s right after a :, which with the anchor\'s own : makes ::mf-insert, not a directive: put it before the : or after a space')
    }
    refuse(kind === 'insert'
      ? 'it\'s inside markup, such as a link, emphasis, an escape, an entity or HTML: put it before or after that'
      : 'the format can\'t hold an anchor around that text: select more or less of it')
  }
  return { text: put, anchored: kind === 'insert' ? undefined : enclosedHash(put, after.anchors, a), form }
}

// places reports whether placeAnchor places what it's given, not refusing.
function places (text, what) {
  try {
    placeAnchor(text, what)
    return true
  } catch (e) {
    if (e instanceof Refusal) return false
    throw e
  }
}

// shape returns the tree under node as text, without positions, with each
// node that ours picks replaced by what it encloses, and adjacent text merged.
function shape (node, ours) {
  const kids = (n) => {
    const out = []
    for (const c of n.children ?? []) {
      if (!ours(c)) {
        out.push(c)
        continue
      }
      if (c.type === 'textDirective' && c.name === 'mf-insert') continue
      out.push(...kids({ children: c.children.filter((k) => !k.data?.directiveLabel) }))
    }
    return out.reduce((merged, c) => {
      const last = merged.at(-1)
      if (c.type === 'text' && last?.type === 'text') merged[merged.length - 1] = { ...last, value: last.value + c.value }
      else merged.push(c)
      return merged
    }, [])
  }
  const plain = (n) => {
    const { position, children, ...rest } = n
    return children ? { ...rest, children: kids(n).map(plain) } : rest
  }
  return JSON.stringify(plain(node))
}

// refuseAnchor refuses a span from start to end (a point, when they're equal)
// that is inside anchor a, across part of it, or around it.
function refuseAnchor (refuse, req, a, start, end) {
  const own = a.req === req
  const whose = own ? `${req}'s own anchor for slot ${a.id}` : `${a.req}'s anchor for slot ${a.id}`
  const inStart = a.start < start && start < a.end
  const inEnd = a.start < end && end < a.end
  if (inStart && inEnd) {
    refuse(own ? `it's inside ${whose}` : `it's inside ${whose}: write it in that slot's text, after ${a.req}`)
  }
  if (inStart || inEnd) refuse(`it's across part of ${whose}`)
  if (start < end && start <= a.start && a.end <= end) {
    refuse(own ? `it's around ${whose}` : `it's around ${whose}: write it in that slot's text, after ${a.req}`)
  }
}

// textBlock returns the deepest line of text (a paragraph, heading or term)
// whose text holds the span from start to end, or undefined.
function textBlock (tree, start, end) {
  let found
  walk(tree, (n) => {
    if (!TEXT_BLOCKS.has(n.type) || !n.children?.length) return
    if (off(n.children[0]).start <= start && end <= off(n.children.at(-1)).end) found = n
  })
  return found
}

// widen returns the span from start to end in block, widened until it cuts no
// inline node but text.
function widen (block, start, end) {
  const span = { start, end }
  for (let changed = true; changed;) {
    changed = false
    walk(block, (n) => {
      if (n === block || n.type === 'text') return
      const { start: s, end: e } = off(n)
      if ((s < span.start && span.start < e) || (s < span.end && span.end < e)) {
        span.start = Math.min(span.start, s)
        span.end = Math.max(span.end, e)
        changed = true
      }
    })
  }
  return span
}

// placeLeaf puts a leaf anchor, markup, on a line of its own between the
// top-level blocks around offset at, adding the blank lines that set it off
// and keeping those already there.
function placeLeaf (text, tree, at, markup) {
  const next = tree.children.find((n) => off(n).start >= at)
  const p = next ? lineStart(text, off(next).start) : text.length
  const nl = newline(text)
  const before = text.slice(0, p)
  const after = text.slice(p)
  const gapBefore = before === '' || BLANK_END.test(before) ? '' : before.endsWith('\n') ? nl : nl + nl
  const tail = after === '' ? (before.endsWith('\n') ? nl : '') : BLANK_START.test(after) ? nl : nl + nl
  return before + gapBefore + markup + tail + after
}

// placeContainer puts a container anchor, opened with open, around the whole
// lines of span, with a blank line before and after each fence.
function placeContainer (text, span, open) {
  const inner = text.slice(span.start, span.end)
  const longest = Math.max(0, ...[...inner.matchAll(/^[ \t>]*(:{3,})/gm)].map((m) => m[1].length))
  const fence = ':'.repeat(Math.max(3, longest + 1))
  const nl = newline(text)
  const before = text.slice(0, span.start)
  const after = text.slice(span.end)
  const gapBefore = before === '' || BLANK_END.test(before) ? '' : nl
  const rest = after.replace(/^\r?\n/, '')
  const gapAfter = rest === '' || BLANK_START.test(rest) ? '' : nl
  return before + gapBefore + fence + open + nl + nl + inner + nl + nl + fence + gapAfter + after
}

// dropAnchor returns text with req's anchor for slot stripped: a change or
// delete keeps what it encloses, and an insert goes. A block anchor's lines go
// with it, and so does a blank line beside each where one is on both sides,
// so it undoes what placeAnchor did, but for two cases it can't tell apart
// from others. A blank line placeAnchor added between two blocks that had
// none stays. At the end of the text, a block's line takes the blank line
// before it only when a line of text is before that, so text that ended with
// one blank line (`A.\n\n`) drops back without it.
export function dropAnchor (text, req, slot) {
  const a = anchorOf('dropAnchor', text, req, slot)
  if (a.form === 'inline') return a.inner ? cut(text, [[a.start, a.inner.start], [a.inner.end, a.end]]) : cut(text, [[a.start, a.end]])
  const marks = a.inner ? [[a.start, a.inner.start], [a.inner.end, a.end]] : [[a.start, a.end]]
  // A leaf, or a container whose opening and closing fence are each alone on
  // their line, goes with its lines; any other, only its markup.
  const open = lineStart(text, a.start)
  const close = lineStart(text, a.end)
  const alone = !/\S/.test(text.slice(open, a.start) + text.slice(a.end, lineEnd(text, a.end))) &&
    (a.form === 'leaf' || (lineEnd(text, a.start) < (a.inner?.start ?? close) && /^[ \t]*:{3,}$/.test(text.slice(close, a.end))))
  if (!alone) return cut(text, marks)
  const lines = a.form === 'leaf' ? [lineIndex(text, open)] : [lineIndex(text, close), lineIndex(text, open)]
  // Each line keeps its line break, \n or \r\n.
  const all = text.match(/[^\n]*\n|[^\n]+$/g) ?? []
  const blank = (i) => i < 0 || i >= all.length || !all[i].trim()
  for (const i of lines) {
    all.splice(i, 1)
    if (!blank(i - 1) || !blank(i)) continue
    if (i < all.length) all.splice(i, 1)
    else if (i > 1 && !blank(i - 2)) all.splice(i - 1, 1)
  }
  const out = all.join('')
  return text.endsWith('\n') ? out : out.replace(/\r?\n$/, '')
}

// reanchor returns the hash of what req's anchor for slot encloses in text
// now, to write as the slot's anchored. An insert has none.
export function reanchor (text, req, slot) {
  const a = anchorOf('reanchor', text, req, slot)
  if (a.kind === 'insert') throw new Refusal('reanchor', `${req} slot ${slot}`, ['an insert has no hash'])
  return enclosedHash(text, findAnchors(text).anchors, a)
}

// anchorOf returns req's anchor for slot in text, or refuses for command.
function anchorOf (command, text, req, slot) {
  const a = findAnchors(text).anchors.find((x) => x.req === req && x.id === String(slot))
  if (!a) throw new Refusal(command, `${req} slot ${slot}`, [`there's no anchor of ${req} for slot ${slot}`])
  return a
}

// attributes returns an anchor's attributes, quoting a value that needs it;
// in quotes, & and " are written as character references.
const attributes = (req, slot) => `{req=${quote(req)} id=${quote(slot)}}`
const quote = (v) => /^[\w.-]+$/.test(v) ? v : `"${v.replace(/&/g, '&amp;').replace(/"/g, '&quot;')}"`

const article = (kind) => kind === 'insert' ? 'an' : 'a'
const off = (n) => ({ start: n.position.start.offset, end: n.position.end.offset })
const lineStart = (text, at) => text.lastIndexOf('\n', at - 1) + 1
// lineEnd returns the end of the line at offset at, before its \n or \r\n.
const lineEnd = (text, at) => {
  const i = text.indexOf('\n', at)
  return i === -1 ? text.length : text[i - 1] === '\r' ? i - 1 : i
}
// newline returns the line ending text uses: \r\n if it has one, else \n.
const newline = (text) => text.includes('\r\n') ? '\r\n' : '\n'
// BLANK_END and BLANK_START match text that ends, or starts, with a blank line.
const BLANK_END = /(^|\n)[ \t]*\r?\n$/
const BLANK_START = /^[ \t]*\r?\n/
const lineIndex = (text, at) => text.slice(0, at).split('\n').length - 1

// cut returns text without the spans in spans, in order and apart.
const cut = (text, spans) => spans.reduceRight((t, [from, to]) => t.slice(0, from) + t.slice(to), text)

const byKey = (x, y) => (x[0] < y[0] ? -1 : x[0] > y[0] ? 1 : 0)

// bySlot orders slot ids: those that are numbers first, by value, then the
// rest.
function bySlot (x, y) {
  const [nx, ny] = [x, y].map((s) => /^\d+$/.test(s) ? Number(s) : null)
  if (nx !== null && ny !== null) return nx - ny || (x < y ? -1 : x > y ? 1 : 0)
  if (nx !== null) return -1
  if (ny !== null) return 1
  return x < y ? -1 : x > y ? 1 : 0
}
