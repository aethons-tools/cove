// metafore/map.js: metafore's map, metafore/map.yml (metafore-map.md in the
// architecture book, after the status view design's §1 "The map file"). It
// reads and validates the map, gives a book page its label in the form the
// tickets' `page:` labels use, and matches labels against a district's globs.
import fs from 'node:fs'
import path from 'node:path'
import YAML from 'yaml'

export const MAP = 'metafore/map.yml'

// readMap reads root's metafore/map.yml and returns {map, problems}:
//   map: {title, districts: [{id, name, at: [x, y], size: [w, d], height,
//     outside, teams: [team], pages: [glob]}], links: [[id, id]]}, with
//     height 1, outside false, and teams and pages [] by default; null when
//     there is no map.yml, or it has an error;
//   problems: [{level: 'error', code: 'bad-map', line, message}];
//   lines: each district's line in map.yml, in the map's order.
// With no map.yml, there is no problem.
export function readMap (root) {
  const file = path.join(root, MAP)
  if (!fs.existsSync(file)) return { map: null, problems: [], lines: [] }
  const problems = []
  const counter = new YAML.LineCounter()
  const doc = YAML.parseDocument(fs.readFileSync(file, 'utf8'), { lineCounter: counter })
  const lineOf = (node) => (node?.range ? counter.linePos(node.range[0]).line : 1)
  const problem = (node, message) => problems.push({ level: 'error', code: 'bad-map', line: lineOf(node), message })
  if (doc.errors.length) {
    for (const e of doc.errors) problems.push({ level: 'error', code: 'bad-map', line: e.linePos?.[0]?.line ?? 1, message: `map.yml isn't valid YAML: ${e.message.split('\n')[0]}` })
    return { map: null, problems, lines: [] }
  }
  const top = doc.contents
  const y = doc.toJS() ?? {}
  if (!YAML.isMap(top)) {
    problem(top, 'map.yml is not a mapping')
    return { map: null, problems, lines: [] }
  }
  if (typeof y.title !== 'string') problem(top, 'map.yml has no title')
  const nodes = top.get('districts', true)
  if (!YAML.isSeq(nodes)) problem(nodes ?? top, 'map.yml has no list of districts')
  const districts = []
  const lines = []
  const ids = new Set()
  for (const [i, d] of (YAML.isSeq(nodes) ? y.districts : []).entries()) {
    const node = nodes.items[i]
    if (!d || typeof d !== 'object' || Array.isArray(d)) {
      problem(node, `district ${i + 1} is not a mapping`)
      continue
    }
    const name = typeof d.id === 'string' && d.id ? d.id : `${i + 1}`
    if (typeof d.id !== 'string' || !d.id) problem(node, `district ${name} has no id`)
    else if (d.id === '_unplaced') problem(node, 'district _unplaced: the id is the view\'s own lot')
    else if (ids.has(d.id)) problem(node, `two districts with id ${d.id}`)
    else ids.add(d.id)
    if (typeof d.name !== 'string' || !d.name) problem(node, `district ${name} has no name`)
    for (const f of ['at', 'size']) {
      if (!(Array.isArray(d[f]) && d[f].length === 2 && d[f].every(Number.isFinite))) problem(node, `district ${name}'s ${f} is not two numbers`)
    }
    if (d.height !== undefined && !Number.isFinite(d.height)) problem(node, `district ${name}'s height is not a number`)
    if (d.outside !== undefined && typeof d.outside !== 'boolean') problem(node, `district ${name}'s outside is not true or false`)
    for (const f of ['teams', 'pages']) {
      if (d[f] !== undefined && !(Array.isArray(d[f]) && d[f].every((s) => typeof s === 'string'))) problem(node, `district ${name}'s ${f} is not a list of strings`)
    }
    if (Array.isArray(d.pages)) {
      for (const g of d.pages) if (typeof g === 'string' && typeof compile(g) === 'string') problem(node, `district ${name}'s page glob ${g}: ${compile(g)}`)
    }
    lines.push(lineOf(node))
    districts.push({
      id: d.id,
      name: d.name,
      at: d.at,
      size: d.size,
      height: d.height ?? 1,
      outside: d.outside ?? false,
      teams: d.teams ?? [],
      pages: d.pages ?? []
    })
  }
  const linkNodes = top.get('links', true)
  if (y.links !== undefined && !YAML.isSeq(linkNodes)) problem(linkNodes, 'map.yml\'s links is not a list')
  const links = YAML.isSeq(linkNodes) ? y.links : []
  for (const [i, l] of links.entries()) {
    const node = linkNodes.items[i]
    if (!(Array.isArray(l) && l.length === 2 && l.every((id) => typeof id === 'string'))) problem(node, `link ${i + 1} is not two district ids`)
    else for (const id of l) if (!ids.has(id)) problem(node, `link ${l.join(' – ')} names ${id}, which is no district`)
  }
  if (problems.length) return { map: null, problems, lines }
  return { map: { title: y.title, districts, links }, problems, lines }
}

// pageLabel returns a book page's label, in the tickets' `page:` form, from
// its book's name and its catalog id (catalog.js): the architecture book's
// pages take arch/ in front; the other books' (the help book's ROOT/…) are
// their ids as they are.
export const pageLabel = (book, id) => (book === 'architecture' ? `arch/${id}` : id)

// matches says whether label matches glob, as Go's path.Match does, which
// the status view places tickets with: * and ? don't cross a /, and [...]
// (or [^...]) is a class. A malformed glob matches nothing, as path.Match errs.
export function matches (glob, label) {
  const re = compile(glob)
  return typeof re !== 'string' && re.test(label)
}

// compile returns glob as a RegExp, or, when it is malformed, why: what
// path.Match rejects with ErrBadPattern (a \ at the end, a [ with no ], an
// empty class, an unescaped - or ] where a class wants a character), and a
// range from high to low, which path.Match takes but which matches nothing.
function compile (glob) {
  const cs = Array.from(glob)
  let i = 0
  const esc = () => {
    const c = cs[i++]
    if (c === undefined) return null
    if (c === '\\') return cs[i++] ?? null
    return c === '-' || c === ']' ? null : c
  }
  let re = ''
  while (i < cs.length) {
    const c = cs[i++]
    if (c === '*') re += '[^/]*'
    else if (c === '?') re += '[^/]'
    else if (c === '\\') {
      if (i >= cs.length) return 'it ends in \\'
      re += escape(cs[i++])
    } else if (c === '[') {
      let body = ''
      if (cs[i] === '^') {
        body += '^'
        i++
      }
      let ranges = 0
      for (;;) {
        if (i >= cs.length) return 'a [ has no ]'
        if (cs[i] === ']' && ranges) {
          i++
          break
        }
        const lo = esc()
        if (lo === null) return 'a class has a bad character'
        let hi = lo
        if (cs[i] === '-') {
          i++
          hi = esc()
          if (hi === null) return 'a class has a bad range'
          if (hi.codePointAt(0) < lo.codePointAt(0)) return `the range ${lo}-${hi} runs backwards`
        }
        body += lo === hi ? escapeIn(lo) : `${escapeIn(lo)}-${escapeIn(hi)}`
        ranges++
      }
      re += `[${body}]`
    } else re += escape(c)
  }
  return new RegExp(`^${re}$`, 'u')
}

const escape = (c) => c.replace(/[.*+?^${}()|[\]\\/]/g, '\\$&')
const escapeIn = (c) => c.replace(/[\]\\^-]/g, '\\$&')
