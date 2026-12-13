// requests/model.js: the model of metafore's requests that apply, remove,
// check and overlay share (metafore-requests.md in the architecture book, after
// the book-as-home design's §6 "Metafore"). It loads a repository's pages and
// requests, finds the request anchors in a page or a slot's text, hashes
// enclosed text, and works out what is wrong with each request. It changes
// nothing on disk.
import crypto from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import YAML from 'yaml'
import { parsePage } from '../lib/tree.js'

export const BOOKS = 'metafore/books'
export const REQUESTS = 'metafore/requests'
export const REQUEST_YML = 'request.yml'

// The anchors, by node type and name, and the change each one makes.
const KINDS = {
  containerDirective: { 'mf-change': 'change', 'mf-delete': 'delete' },
  leafDirective: { 'mf-insert': 'insert' },
  textDirective: { 'mf-change': 'change', 'mf-insert': 'insert' }
}
const FORMS = { containerDirective: 'container', leafDirective: 'leaf', textDirective: 'inline' }

const HASH = /^sha256:[0-9a-f]{64}$/
const isHash = (h) => typeof h === 'string' && HASH.test(h)
const FIELDS = new Set(['title', 'changelog', 'standing', 'after', 'removes', 'slots'])
const SLOT_FIELDS = new Set(['anchored', 'text'])

// findAnchors returns the request anchors in text (a page, or a slot's text),
// in source order, and the problems with them and with mf- directives that
// aren't anchors:
//   anchors: [{req, id, kind: 'change'|'insert'|'delete', form:
//     'container'|'leaf'|'inline', start, end, inner: {start, end}|null, line,
//     within: [index]}]
// start and end are the anchor's offsets in text; inner is the span of what it
// encloses (null for an insert, or a change or delete that encloses nothing);
// within lists the indexes, in anchors, of the anchors that enclose it.
//   problems: [{level: 'error', code: 'bad-anchor'|'unclosed-anchor', req?,
//     slot?, line, message}]
// A container anchor needs its own closing fence: one the parser gave to the
// container around it (both opened with ::: say) would stay behind when the
// anchor is taken out, so it is an unclosed-anchor error of its request. So
// is one left open at the end of the text, and one that ends with a container
// directive whose closing fence the anchor took (both opened with :::), which
// leaves the anchor's own fence behind.
export function findAnchors (text) {
  const anchors = []
  const problems = []
  const go = (node, within) => {
    let inside = within
    if (node.name?.startsWith('mf-') && FORMS[node.type]) {
      const anchor = toAnchor(node)
      if (typeof anchor === 'string') problems.push({ level: 'error', code: 'bad-anchor', line: node.position.start.line, message: anchor })
      else {
        anchors.push({ ...anchor, within })
        inside = [...within, anchors.length - 1]
        if (anchor.form === 'container') {
          const unclosed = (why) => problems.push({ level: 'error', code: 'unclosed-anchor', req: anchor.req, slot: anchor.id, line: anchor.line, message: `${anchor.req}'s anchor for slot ${anchor.id} ${why}` })
          const last = node.children.at(-1)
          if (!closed(text, anchor)) {
            // A fence after its end is the container's around it.
            unclosed(/^[\s>]*:{3,}/.test(text.slice(anchor.end))
              ? 'has no closing fence of its own: give the container around it a longer fence, such as ::::'
              : 'has no closing fence of its own: end it with one, such as :::')
          } else if (last?.type === 'containerDirective' && !last.data?.directiveLabel && !closed(text, span(last))) {
            unclosed(`took the closing fence of the :::${last.name} it ends with: give the anchor a longer fence than that one's`)
          }
        }
      }
    }
    for (const child of node.children ?? []) go(child, inside)
  }
  go(parsePage(text), [])
  return { anchors, problems }
}

// closed reports whether a container anchor (or a span's container
// directive), in text, has a closing fence of its own: a `:` after what it
// encloses (or its opening line, when it encloses nothing) and before its end.
// One the parser gave to the container around it is past its end; anything
// else there is whitespace and line prefixes.
function closed (text, anchor) {
  const line = text.indexOf('\n', anchor.start)
  const from = anchor.inner ? anchor.inner.end : line === -1 ? anchor.end : Math.min(line, anchor.end)
  return text.slice(from, anchor.end).includes(':')
}

// span returns a container directive's start, end and inner, as an anchor's.
function span (node) {
  const body = node.children.filter((c) => !c.data?.directiveLabel)
  const inner = body.length ? { start: body[0].position.start.offset, end: body.at(-1).position.end.offset } : null
  return { start: node.position.start.offset, end: node.position.end.offset, inner }
}

// toAnchor returns a directive's anchor, or why it isn't one.
function toAnchor (node) {
  const form = FORMS[node.type]
  const kind = KINDS[node.type][node.name]
  if (!kind) return `${node.name} can't be written as ${form === 'inline' ? 'an' : 'a'} ${form} directive`
  const { req, id } = node.attributes ?? {}
  if (!req || !id) return `${node.name} needs a req and an id`
  const { start, end, inner } = span(kind === 'insert' ? { ...node, children: [] } : node)
  return { req, id, kind, form, start, end, inner, line: node.position.start.line }
}

// strip returns text from start to end with the anchors in it stripped: a
// change or delete keeps what it encloses, and an insert goes. anchors are
// findAnchors(text)'s; an anchor that isn't wholly in the span is kept.
export function strip (text, anchors = findAnchors(text).anchors, start = 0, end = text.length) {
  const cuts = []
  for (const a of anchors) {
    if (a.start < start || a.end > end) continue
    if (a.inner) cuts.push([a.start, a.inner.start], [a.inner.end, a.end])
    else cuts.push([a.start, a.end])
  }
  cuts.sort((x, y) => x[0] - y[0])
  let out = ''
  let at = start
  for (const [from, to] of cuts) {
    if (from > at) out += text.slice(at, from)
    at = Math.max(at, to)
  }
  return out + text.slice(at, end)
}

// hash returns the hash of text whose anchors are already stripped: sha256 of
// the text with each run of whitespace collapsed to one space, and none at the
// ends.
export function hash (text) {
  const collapsed = text.replace(/\s+/g, ' ').trim()
  return `sha256:${crypto.createHash('sha256').update(collapsed).digest('hex')}`
}

// enclosedHash returns the hash of what anchor (one of anchors, found in text)
// encloses. pageHash returns the hash of a whole page, as `removes` holds it.
export const enclosedHash = (text, anchors, anchor) =>
  hash(anchor.inner ? strip(text, anchors, anchor.inner.start, anchor.inner.end) : '')
export const pageHash = (text) => hash(strip(text))

// parseRequest validates a request.yml's text and returns
//   request: {id, title, changelog, standing, after: [id],
//     removes: Map<page, hash>, slots: Map<slot id, {anchored?, text?}>,
//     files: []}
// (undefined when the text isn't a YAML mapping), and its problems:
// [{level: 'error', code: 'bad-request', req, message}].
export function parseRequest (id, text) {
  const problems = []
  const bad = (message) => problems.push({ level: 'error', code: 'bad-request', req: id, message: `${REQUEST_YML}: ${message}` })
  const doc = YAML.parseDocument(text)
  if (doc.errors.length) {
    for (const e of doc.errors) bad(`isn't valid YAML: ${e.message.split('\n')[0]}`)
    return { problems }
  }
  // The parser takes 1 and "1" as two keys, but toJS() merges them, so they
  // are a duplicate key too.
  let duplicate = false
  YAML.visit(doc, {
    Map (_, map) {
      const keys = new Set()
      for (const { key } of map.items) {
        const k = String(YAML.isScalar(key) ? key.value : key)
        if (keys.has(k)) {
          bad(`duplicate key "${k}"`)
          duplicate = true
        }
        keys.add(k)
      }
    }
  })
  if (duplicate) return { problems }
  const yml = doc.toJS()
  if (!yml || typeof yml !== 'object' || Array.isArray(yml)) {
    bad('isn\'t a mapping of fields')
    return { problems }
  }
  for (const field of Object.keys(yml)) if (!FIELDS.has(field)) bad(`unknown field "${field}"`)
  for (const field of ['title', 'changelog']) {
    if (typeof yml[field] !== 'string' || !yml[field].trim()) bad(`${field} must be text`)
  }
  if (typeof yml.changelog === 'string' && yml.changelog.trim().includes('\n')) bad('changelog must be one line')
  if (yml.standing !== undefined && typeof yml.standing !== 'boolean') bad('standing must be true or false')
  const after = yml.after ?? []
  if (!Array.isArray(after) || !after.every((a) => typeof a === 'string' && a)) bad('after must be a list of request ids')
  else if (after.includes(id)) bad('after can\'t name the request itself')

  const removes = new Map()
  const removesOK = isMapping(yml.removes ?? {})
  if (!removesOK) bad('removes must map pages to hashes')
  for (const [page, h] of Object.entries(removesOK ? yml.removes ?? {} : {})) {
    if (!isHash(h)) bad(`removes: ${page} needs a sha256: hash`)
    removes.set(page, h)
  }

  const slots = new Map()
  const slotsOK = isMapping(yml.slots ?? {})
  if (!slotsOK) bad('slots must map slot ids to slots')
  for (const [slot, value] of Object.entries(slotsOK ? yml.slots ?? {} : {})) {
    if (!isMapping(value)) {
      bad(`slot ${slot} must be a mapping with anchored, text or both`)
      continue
    }
    for (const field of Object.keys(value)) if (!SLOT_FIELDS.has(field)) bad(`slot ${slot}: unknown field "${field}"`)
    if (value.anchored === undefined && value.text === undefined) bad(`slot ${slot} has neither anchored nor text`)
    if (value.anchored !== undefined && !isHash(value.anchored)) bad(`slot ${slot}: anchored must be a sha256: hash`)
    if (value.text !== undefined && typeof value.text !== 'string') bad(`slot ${slot}: text must be text`)
    slots.set(slot, { anchored: value.anchored, text: value.text })
  }
  const request = {
    id,
    title: yml.title,
    changelog: yml.changelog,
    standing: yml.standing === true,
    after: Array.isArray(after) ? after : [],
    removes,
    slots,
    files: []
  }
  return { request, problems }
}

const isMapping = (v) => v !== null && typeof v === 'object' && !Array.isArray(v)

// load reads a repository's books and requests from root, its working tree:
//   pages: Map<page, text>, every .md file under metafore/books/, by its path
//     there;
//   requests: Map<id, request> (parseRequest's), each request's files being
//     the paths, under metafore/books/, of the new files in its directory;
//   broken: Set<id> of the requests that have a directory but no request
//     parseRequest could read;
//   problems: parseRequest's, and a directory with no request.yml.
export function load (root) {
  const pages = new Map()
  const books = path.join(root, BOOKS)
  for (const p of files(books)) if (p.endsWith('.md')) pages.set(p, fs.readFileSync(path.join(books, p), 'utf8'))

  const requests = new Map()
  const broken = new Set()
  const problems = []
  const dir = path.join(root, REQUESTS)
  const ids = fs.existsSync(dir) ? fs.readdirSync(dir, { withFileTypes: true }).filter((e) => e.isDirectory()).map((e) => e.name).sort() : []
  for (const id of ids) {
    const all = files(path.join(dir, id))
    if (!all.includes(REQUEST_YML)) {
      problems.push({ level: 'error', code: 'bad-request', req: id, message: `${REQUESTS}/${id} has no ${REQUEST_YML}` })
      broken.add(id)
      continue
    }
    const parsed = parseRequest(id, fs.readFileSync(path.join(dir, id, REQUEST_YML), 'utf8'))
    problems.push(...parsed.problems)
    if (!parsed.request) {
      broken.add(id)
      continue
    }
    parsed.request.files = all.filter((p) => p !== REQUEST_YML)
    requests.set(id, parsed.request)
  }
  return { pages, requests, broken, problems }
}

// files returns the paths of the files under dir, `/`-separated and sorted,
// leaving out dot files and folders; none when there is no dir.
function files (dir) {
  if (!fs.existsSync(dir)) return []
  return fs.readdirSync(dir, { recursive: true, withFileTypes: true })
    .filter((e) => e.isFile())
    .map((e) => path.relative(dir, path.join(e.parentPath, e.name)).split(path.sep).join('/'))
    .filter((p) => !p.split('/').some((s) => s.startsWith('.')))
    .sort()
}

// analyze works out the anchors and the state of each request in {pages,
// requests, broken?} (load's, or the same in memory; an anchor of a broken
// request is not reported as having no request). It returns
//   anchors: findAnchors' anchors, each with its place: {page} or {req, slot}
//     (a slot's text, whose offsets and lines they are in);
//   problems: [{level, code, req?, slot?, place?, line?, message}], level
//     'error' for what makes the format unreadable and 'decision' for what
//     a person or agent settles (metafore-requests.md, "The findings");
//   states: Map<id, state>, state being {conflicts: [id], stale: [{slot} or
//     {page}, with anchored and actual hashes], blockedBy: [id], unanchored:
//     [slot id], notAfter: [id], errors: n, ready: boolean}.
export function analyze ({ pages, requests, broken = new Set() }) {
  const anchors = []
  const problems = []
  const scan = (place, text) => {
    const found = findAnchors(text)
    const base = anchors.length
    const entry = { place, text, anchors: found.anchors }
    for (const a of found.anchors) anchors.push({ ...a, within: a.within.map((i) => base + i), place, entry })
    for (const p of found.problems) problems.push({ ...p, place })
  }
  for (const [page, text] of [...pages].sort(byKey)) scan({ page }, text)
  for (const [id, r] of [...requests].sort(byKey)) {
    for (const [slot, s] of r.slots) if (s.text !== undefined) scan({ req: id, slot }, s.text)
  }

  const states = new Map()
  for (const id of requests.keys()) {
    states.set(id, { conflicts: [], stale: [], blockedBy: [], unanchored: [], notAfter: [], errors: 0, ready: false })
  }
  const report = (level, code, a, message) => problems.push({ level, code, req: a.req, slot: a.id, place: a.place, line: a.line, message })

  const first = new Map()
  for (const a of anchors) {
    const r = requests.get(a.req)
    if (!r) {
      if (broken.has(a.req)) continue
      report('error', 'no-request', a, `an anchor of ${a.req}, which has no request`)
      continue
    }
    const key = `${a.req}\0${a.id}`
    if (first.has(key)) report('error', 'duplicate-slot', a, `${a.req} has two anchors with slot id ${a.id}`)
    else first.set(key, a)
    if (!r.slots.has(a.id)) report('error', 'unknown-slot', a, `${a.req} has no slot ${a.id}`)
    for (const i of a.within) {
      const outer = anchors[i]
      if (outer.req === a.req) report('error', 'self-nested', a, `an anchor of ${a.req} inside its own slot ${outer.id}`)
      else if (!states.get(a.req).conflicts.includes(outer.req)) {
        states.get(a.req).conflicts.push(outer.req)
        report('decision', 'conflict', a, `${a.req} is in conflict: its anchor is inside ${outer.req}'s slot ${outer.id}`)
      }
    }
    const holder = a.place.req
    if (holder === a.req) report('error', 'self-nested', a, `an anchor of ${a.req} in its own slot ${a.place.slot}'s text`)
    else if (holder && !r.after.includes(holder) && !states.get(a.req).notAfter.includes(holder)) {
      states.get(a.req).notAfter.push(holder)
      report('decision', 'not-after', a, `${a.req} has an anchor in ${holder}'s slot text but isn't after ${holder}`)
    }
  }

  for (const [id, r] of requests) {
    const state = states.get(id)
    for (const [slot, s] of r.slots) {
      const a = first.get(`${id}\0${slot}`)
      const where = { level: 'decision', req: id, slot }
      if (!a) {
        state.unanchored.push(slot)
        problems.push({ ...where, code: 'unanchored', message: `${id}'s slot ${slot} has no anchor` })
        continue
      }
      const mismatch = slotMismatch(a.kind, s)
      if (mismatch) {
        report('error', 'slot-mismatch', a, `${id}'s slot ${slot} is for ${a.kind === 'insert' ? 'an' : 'a'} ${a.kind}, so it ${mismatch}`)
        continue
      }
      if (!s.anchored) continue
      const actual = enclosedHash(a.entry.text, a.entry.anchors, a)
      if (actual !== s.anchored) {
        state.stale.push({ slot, anchored: s.anchored, actual })
        report('decision', 'stale', a, `${id}'s slot ${slot}: the text its anchor encloses has changed`)
      }
    }
    for (const [page, anchored] of r.removes) {
      const text = pages.get(page)
      const actual = text === undefined ? null : pageHash(text)
      if (actual === anchored) continue
      state.stale.push({ page, anchored, actual })
      problems.push({ level: 'decision', code: 'stale', req: id, place: { page }, message: text === undefined ? `${id} removes ${page}, which isn't there` : `${id} removes ${page}, which has changed` })
    }
    state.blockedBy = r.after.filter((b) => requests.has(b) || broken.has(b))
    if (goesRound(id, (b) => requests.get(b)?.after ?? [])) {
      problems.push({ level: 'decision', code: 'after-cycle', req: id, message: `${id}'s after leads back to ${id}, so it and the requests on the way block each other for good` })
    }
  }

  for (const p of problems) if (p.level === 'error' && states.has(p.req)) states.get(p.req).errors++
  for (const state of states.values()) {
    state.conflicts.sort()
    state.notAfter.sort()
    state.ready = !state.errors && !state.conflicts.length && !state.stale.length && !state.blockedBy.length &&
      !state.unanchored.length && !state.notAfter.length
  }
  for (const a of anchors) delete a.entry
  return { anchors, problems, states }
}

// goesRound reports whether id is among the ids before(id) leads to.
export function goesRound (id, before) {
  const seen = new Set()
  const todo = [...before(id)]
  while (todo.length) {
    const b = todo.pop()
    if (b === id) return true
    if (seen.has(b)) continue
    seen.add(b)
    todo.push(...before(b))
  }
  return false
}

const byKey = (x, y) => (x[0] < y[0] ? -1 : x[0] > y[0] ? 1 : 0)

// slotMismatch says what a slot lacks or has too many of for its anchor's
// kind: a change has anchored and text, a delete anchored only, an insert text
// only; undefined when it fits.
function slotMismatch (kind, s) {
  const has = { anchored: s.anchored !== undefined, text: s.text !== undefined }
  const want = { change: { anchored: true, text: true }, delete: { anchored: true, text: false }, insert: { anchored: false, text: true } }[kind]
  for (const field of ['anchored', 'text']) {
    if (want[field] && !has[field]) return `needs ${field}`
    if (!want[field] && has[field]) return `can't have ${field}`
  }
}

// model loads the repository at root and analyzes it: load's pages, requests
// and problems, with analyze's anchors, problems and states.
export function model (root) {
  const loaded = load(root)
  const analyzed = analyze(loaded)
  return { ...loaded, ...analyzed, problems: [...loaded.problems, ...analyzed.problems] }
}
