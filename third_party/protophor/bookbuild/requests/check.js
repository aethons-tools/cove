// requests/check.js: metafore's Check (metafore-requests.md in the
// architecture book, after the book-as-home design's §6 "Metafore"). It lists
// what is wrong with a repository's requests, as requests/model.js works it
// out, and with its map, metafore/map.yml (metafore/map.js), with the file
// and line each finding is at. It reports; it fixes nothing.
import fs from 'node:fs'
import path from 'node:path'
import YAML from 'yaml'
import { catalog } from '../catalog.js'
import { MAP, matches, pageLabel, readMap } from '../metafore/map.js'
import { BOOKS, REQUESTS, REQUEST_YML, model } from './model.js'

// check returns the findings for the repository at root, sorted by file and
// line:
//   [{level, code, req?, slot?, file, line, message}]
// level is the model's: 'error' for what makes the format unreadable, which
// fails the gate, and 'decision' for what the editor agent settles. A request
// blocked by `after` is reported too, at level 'info' with code
// 'after-blocked': it settles itself when the earlier request lands. file is
// the path from root; line is 1-based, at the anchor where there is one, else
// at the request.yml entry the finding is about (null for a request directory
// with no request.yml). The map's findings are mapFindings'.
export function check (root) {
  const m = model(root)
  const ymls = new Map()
  const yml = (id) => {
    if (!ymls.has(id)) ymls.set(id, requestYml(root, id))
    return ymls.get(id)
  }
  const findings = m.problems.map((p) => ({ level: p.level, code: p.code, req: p.req, slot: p.slot, ...where(p, yml), message: p.message }))
  for (const [id, state] of m.states) {
    if (!state.blockedBy.length) continue
    const y = yml(id)
    findings.push({
      level: 'info',
      code: 'after-blocked',
      req: id,
      file: y.file,
      line: y.at(['after']),
      message: `${id} is after ${state.blockedBy.join(', ')}, which ${state.blockedBy.length === 1 ? 'is' : 'are'} still open`
    })
  }
  findings.push(...mapFindings(root))
  for (const f of findings) for (const k of ['req', 'slot']) if (f[k] === undefined) delete f[k]
  return findings.sort((x, y) => (x.file < y.file ? -1 : x.file > y.file ? 1 : (x.line ?? 0) - (y.line ?? 0)))
}

// mapFindings returns the findings on root's metafore/map.yml: readMap's
// errors (code 'bad-map'), and, at level 'info', each district whose pages
// match no page in the books ('map-empty-district', at the district) and
// each page that no district covers ('map-uncovered-page', at the page), and
// bookPages' 'bad-label' errors. A repository with no map.yml has none.
function mapFindings (root) {
  const { map, problems, lines } = readMap(root)
  const findings = problems.map((p) => ({ level: p.level, code: p.code, file: MAP, line: p.line, message: p.message }))
  if (!map) return findings
  const { pages, messages } = bookPages(root)
  findings.push(...messages)
  map.districts.forEach((d, i) => {
    if (!pages.some((p) => d.pages.some((g) => matches(g, p.label)))) {
      findings.push({ level: 'info', code: 'map-empty-district', file: MAP, line: lines[i], message: `district ${d.id} covers no page` })
    }
  })
  for (const p of pages) {
    if (!map.districts.some((d) => d.pages.some((g) => matches(g, p.label)))) {
      findings.push({ level: 'info', code: 'map-uncovered-page', file: p.file, line: 1, message: `no district covers ${p.label}` })
    }
  }
  return findings
}

// bookPages returns each page of each book in root's metafore/books/ (a
// folder with a book.yml), as {file: its path from root, label: pageLabel's},
// and a 'bad-label' finding for each book whose book.yml's label isn't one,
// so its pages' labels, which go without it, aren't taken for the cause.
function bookPages (root) {
  const dir = path.join(root, BOOKS)
  if (!fs.existsSync(dir)) return { pages: [], messages: [] }
  const pages = []
  const messages = []
  for (const e of fs.readdirSync(dir, { withFileTypes: true }).sort((a, b) => (a.name < b.name ? -1 : 1))) {
    if (!e.isDirectory() || !fs.existsSync(path.join(dir, e.name, 'book.yml'))) continue
    const c = catalog(path.join(dir, e.name))
    for (const m of c.messages) {
      if (m.code === 'bad-label') messages.push({ level: m.level, code: m.code, file: `${BOOKS}/${e.name}/${m.file}`, line: m.line, message: m.message })
    }
    for (const [p, page] of c.pages) pages.push({ file: `${BOOKS}/${e.name}/${p}`, label: pageLabel(c.book.label, page.id) })
  }
  return { pages, messages }
}

// failed says whether findings fail the gate: whether any is an error.
export const failed = (findings) => findings.some((f) => f.level === 'error')

// where returns a problem's {file, line}: an anchor's or a bad-anchor's in its
// page, or in its slot's text in request.yml; otherwise the request.yml entry
// the problem is about.
function where (p, yml) {
  const place = p.place
  if (place?.page !== undefined && p.line !== undefined) return { file: `${BOOKS}/${place.page}`, line: p.line }
  if (place?.req !== undefined) {
    const y = yml(place.req)
    return { file: y.file, line: y.textLine(place.slot, p.line) }
  }
  const y = yml(p.req)
  if (!y.exists) return { file: `${REQUESTS}/${p.req}`, line: null }
  if (place?.page !== undefined) return { file: y.file, line: y.at(['removes', place.page]) }
  if (p.code === 'after-cycle') return { file: y.file, line: y.at(['after']) }
  if (p.slot !== undefined) return { file: y.file, line: y.at(['slots', p.slot]) }
  return { file: y.file, line: 1 }
}

// requestYml reads request id's request.yml under root, for the lines of its
// entries: {file, exists, at(keys), textLine(slot, line)}. at returns the line
// of the entry at keys (compared as strings, so slot 1 is "1"), or 1 when there
// is none. textLine returns the line in the file of line (1-based) of a slot's
// text: exact in a literal block scalar (|), where each line of the text is a
// line of the file; the text: entry's line in any other scalar, whose folding
// joins lines.
export function requestYml (root, id) {
  const file = `${REQUESTS}/${id}/${REQUEST_YML}`
  const full = path.join(root, file)
  const exists = fs.statSync(full, { throwIfNoEntry: false })?.isFile() ?? false
  const counter = new YAML.LineCounter()
  const doc = exists ? YAML.parseDocument(fs.readFileSync(full, 'utf8'), { lineCounter: counter, uniqueKeys: false }) : null
  const lineOf = (offset) => counter.linePos(offset).line
  const pair = (keys) => {
    let node = doc?.contents
    let found
    for (const key of keys) {
      found = YAML.isMap(node) ? node.items.find((i) => String(YAML.isScalar(i.key) ? i.key.value : i.key) === key) : undefined
      if (!found) return undefined
      node = found.value
    }
    return found
  }
  const at = (keys) => {
    const p = pair(keys)
    return p?.key?.range ? lineOf(p.key.range[0]) : 1
  }
  const textLine = (slot, line) => {
    const value = pair(['slots', slot, 'text'])?.value
    if (value?.type !== 'BLOCK_LITERAL' || !value.range) return at(['slots', slot, 'text'])
    return lineOf(value.range[0]) + line
  }
  return { file, exists, at, textLine }
}
