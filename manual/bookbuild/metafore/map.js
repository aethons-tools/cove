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
  if (!Array.isArray(y.districts)) problem(nodes ?? top, 'map.yml has no list of districts')
  const districts = []
  const lines = []
  const ids = new Set()
  for (const [i, d] of (Array.isArray(y.districts) ? y.districts : []).entries()) {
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
  if (y.links !== undefined && !Array.isArray(y.links)) problem(linkNodes, 'map.yml\'s links is not a list')
  const links = Array.isArray(y.links) ? y.links : []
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
// (or [^...]) is a class.
export function matches (glob, label) {
  let re = ''
  for (let i = 0; i < glob.length; i++) {
    const c = glob[i]
    if (c === '*') re += '[^/]*'
    else if (c === '?') re += '[^/]'
    else if (c === '\\' && i + 1 < glob.length) re += escape(glob[++i])
    else if (c === '[') {
      const end = glob.indexOf(']', i + 2)
      if (end < 0) return false // a malformed pattern matches nothing, as path.Match errs
      const body = glob.slice(i + 1, end)
      re += `[${body}]`
      i = end
    } else re += escape(c)
  }
  return new RegExp(`^${re}$`).test(label)
}

const escape = (c) => c.replace(/[.*+?^${}()|[\]\\/-]/g, '\\$&')
