// changes/compare.js: goal's changes (manual-books.md, "Goal's changes";
// the marks: markdown-books.md, "Goal's change marks"). comparePage compares
// a page with its text in the compared version, block by block, and finds its
// change sites; compareBook does it for every page of a book and checks the
// marks against the Changes page. plugins/changes.js draws the sites in
// render(), and the spec board places marks from what they return.
//
// A page's units are its top-level mdast blocks, with a `:::change` container
// standing for the blocks inside it and a `::change` line for nothing (so a
// block that differs only by its mark is no difference), and with front
// matter and comments left out. A unit is marked by the `:::change` container
// around it, else by one inside it, else by the page's `change:`. Where the
// units differ, each run of new or changed units of one change is a site (a
// `::change` line ends a run), and so is removed text with no new text of its
// change in its place, at its `::change` line.
import { posix } from 'node:path'
import GithubSlugger from 'github-slugger'
import YAML from 'yaml'
import { parsePage, text, walk } from '../lib/tree.js'

// The Changes page, at the top of the book's folder.
export const CHANGES = 'changes.md'
// The change of a difference with no mark, with `unmarked: 'show'`.
export const UNMARKED = 'unmarked'
// A change id at the start of a Changes page heading.
const ID = /^[A-Z][A-Z0-9]*-\d+(?![\w-])/
const COMMENTS = /<!--[\s\S]*?-->/g
const UNITS = ['error', 'show']

const isChange = (node, type) => node.type === type && node.name === 'change'

// anchor is a change site's id in the page: its change and its number among
// the page's sites of that change.
export const anchor = (change, k) => `change-${change.toLowerCase()}-${k}`

// comparePage compares goal's text of a page with the compared version's
// (base, null when the page is new) and returns
//   {status: 'new'|'changed'|undefined (no difference),
//    sites: [{change, anchor, offset, line, old: [unit], inserted: [unit],
//             newPage?, mark?, oldWith?: {change, anchor}, replaced?}],
//    blocks: [{start, end, line, kind: 'new'|'changed', change}],
//    removed: [{offset, line}],
//    marks: [{id, line, removed?}], messages: [{level, line, message}],
//    goal, base}
// sites are in page order; a site's offset is where its box goes, before the
// unit at that offset of goal's text (a `::change` line's own offset, for a
// site at one). blocks are goal's new or changed units and removed where
// text was removed with no new text in its place, with their source offsets in
// goal's text. goal and base are the pages' units ({node, key, mark, line}).
// Where text was removed, one of the sites there holds the old text; the
// others there have oldWith, the site that holds it, and that site, when it
// has no new text but the others do, has replaced.
export function comparePage (goalText, baseText, { unmarked = 'error' } = {}) {
  if (!UNITS.includes(unmarked)) throw new Error(`changes: unmarked must be error or show, not ${unmarked}`)
  const show = unmarked === 'show'
  const goal = read(goalText)
  const base = baseText == null ? null : read(baseText)
  const result = { sites: [], blocks: [], removed: [], marks: goal.marks, messages: [...goal.messages], goal: goal.units, base: base?.units ?? [] }
  const fail = (line, message) => { if (!show) result.messages.push({ level: 'error', line, message }) }
  const g = goal.units
  if (!base) {
    result.status = 'new'
    const change = goal.pageChange ?? (show ? UNMARKED : null)
    for (const u of g) result.blocks.push(block(u, 'new', change))
    if (!change) {
      fail(1, 'a new page with no mark: give it `change: <change>` in its front matter')
      return result
    }
    const title = g.findIndex((u) => u.node.type === 'heading' && u.node.depth === 1)
    const at = g[title + 1]
    result.sites.push({ change, offset: at ? at.node.position.start.offset : goalText.length, line: at?.line ?? 1, old: [], inserted: g, newPage: true })
    return finish(result)
  }
  const b = base.units
  for (const hunk of hunks(b.map((u) => u.key), g.map((u) => u.key))) {
    const marks = goal.leaves.filter((m) => m.at >= hunk.g0 && m.at <= hunk.g1)
    const kind = hunk.b0 < hunk.b1 ? 'changed' : 'new'
    const runs = []
    for (let i = hunk.g0; i < hunk.g1; i++) {
      const u = g[i]
      const change = u.mark ?? goal.pageChange ?? marks[0]?.id ?? (show ? UNMARKED : null)
      result.blocks.push(block(u, kind, change))
      if (!change) {
        fail(u.line, `changed text with no mark: ${describe(u)}`)
        continue
      }
      const run = runs.at(-1)
      if (run?.change === change && run.end === i && !marks.some((m) => m.at === i)) run.end = i + 1
      else runs.push({ change, start: i, end: i + 1 })
    }
    const old = b.slice(hunk.b0, hunk.b1)
    if (!old.length) {
      for (const run of runs) result.sites.push(site(run, []))
      continue
    }
    const hunkSites = []
    if (hunk.g0 === hunk.g1) {
      const offset = hunk.g0 < g.length ? g[hunk.g0].start : goalText.length
      result.removed.push({ offset, line: lineAt(goalText, offset) })
    }
    // The removed text goes with the first `::change` line in the hunk, else
    // with the first run: a site of its own, at the line, when no run is of
    // its change.
    const change = marks[0]?.id ?? runs[0]?.change ?? (show ? UNMARKED : null)
    const owner = runs.find((r) => r.change === change)
    if (!change) {
      if (hunk.g0 === hunk.g1) fail(result.removed.at(-1).line, `removed text with no mark: put a \`::change{id=<change>}\` line where it was (${describe(old[0])})`)
    } else if (!owner) {
      const mark = marks[0]
      const at = mark ?? (hunk.g0 < g.length ? { offset: g[hunk.g0].node.position.start.offset, line: g[hunk.g0].line } : { offset: goalText.length, line: lineAt(goalText, goalText.length) })
      hunkSites.push({ change, offset: at.offset, line: at.line, old, inserted: [], ...(mark && { mark: mark.offset }), ...(runs.length && { replaced: true }) })
    }
    for (const run of runs) hunkSites.push(site(run, run === owner ? old : []))
    const holder = hunkSites.find((s) => s.old.length)
    for (const s of hunkSites) {
      if (holder && s !== holder) s.oldWith = holder
      result.sites.push(s)
    }
  }
  if (result.blocks.length || result.removed.length || result.sites.length) result.status = 'changed'
  return finish(result)

  function site (run, old) {
    const first = g[run.start]
    return { change: run.change, offset: first.node.position.start.offset, line: first.line, old, inserted: g.slice(run.start, run.end) }
  }
}

// finish puts a page's sites in page order and numbers them by change.
function finish (result) {
  result.sites.sort((a, b) => a.offset - b.offset || (a.inserted.length ? 1 : 0) - (b.inserted.length ? 1 : 0))
  const count = new Map()
  for (const s of result.sites) {
    count.set(s.change, (count.get(s.change) ?? 0) + 1)
    s.anchor = anchor(s.change, count.get(s.change))
  }
  for (const s of result.sites) {
    if (s.oldWith) s.oldWith = { change: s.oldWith.change, anchor: s.oldWith.anchor }
  }
  return result
}

const block = (u, kind, change) => ({ start: u.node.position.start.offset, end: u.node.position.end.offset, line: u.line, kind, change })

// read parses a page into its units, its marks (with the `::change` lines
// among them as leaves, each at the number of units before it) and its
// front matter's `change:`.
function read (source) {
  const tree = parsePage(source)
  const units = []
  const marks = []
  const leaves = []
  const messages = []
  let pageChange
  const markId = (node) => {
    const id = node.attributes?.id
    if (!id) messages.push({ level: 'error', line: node.position.start.line, message: 'a change mark with no id: give it {id=<change>}' })
    else marks.push({ id, line: node.position.start.line, ...(node.attributes.removed && { removed: node.attributes.removed }) })
    return id || undefined
  }
  const visit = (children, mark, open) => {
    children.forEach((node, i) => {
      // start: where text inserted before the unit goes, outside the change
      // containers it opens.
      const start = i === 0 && open !== undefined ? open : node.position.start.offset
      if (node.type === 'yaml') {
        try { pageChange = YAML.parse(node.value)?.change } catch {}
        if (typeof pageChange !== 'string') pageChange = undefined
        if (pageChange) marks.push({ id: pageChange, line: node.position.start.line + 1 })
        return
      }
      if (node.type === 'html' && node.value.replace(COMMENTS, '').trim() === '') return
      if (isChange(node, 'containerDirective')) return visit(node.children, markId(node) ?? mark, start)
      if (isChange(node, 'leafDirective')) {
        const id = markId(node)
        if (id) leaves.push({ id, at: units.length, offset: node.position.start.offset, line: node.position.start.line })
        return
      }
      let inner
      walk(node, (n) => {
        if (n !== node && isChange(n, 'containerDirective') && n.attributes?.id) inner ??= n.attributes.id
      })
      walk(node, (n) => {
        if (n !== node && (isChange(n, 'containerDirective') || isChange(n, 'leafDirective'))) markId(n)
      })
      units.push({ node, key: key(node), mark: mark ?? inner, start, line: node.position.start.line })
    })
  }
  visit(tree.children)
  return { units, marks, leaves, pageChange, messages, tree }
}

// key is what a unit is compared by: its tree without positions, with its
// change marks dropped.
function key (node) {
  const clean = (n) => {
    const { position, data, children, ...rest } = n
    if (children) rest.children = children.flatMap(unmark).map(clean)
    return rest
  }
  const unmark = (n) => isChange(n, 'containerDirective') ? n.children.flatMap(unmark) : isChange(n, 'leafDirective') ? [] : [n]
  return JSON.stringify(clean(node))
}

function describe (u) {
  const t = text(u.node).replace(/\s+/g, ' ').trim() || u.node.value?.replace(/\s+/g, ' ').trim() || u.node.type
  return '"' + (t.length > 60 ? t.slice(0, 57) + '...' : t) + '"'
}

const lineAt = (source, offset) => source.slice(0, offset).split('\n').length

// hunks returns the runs where b and g differ: b[b0..b1) became g[g0..g1),
// by their longest common subsequence.
export function hunks (b, g) {
  const n = b.length
  const m = g.length
  const lcs = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1))
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) lcs[i][j] = b[i] === g[j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1])
  }
  const out = []
  let i = 0
  let j = 0
  let open = null
  while (i < n || j < m) {
    if (i < n && j < m && b[i] === g[j]) {
      if (open) out.push({ ...open, b1: i, g1: j })
      open = null
      i++
      j++
      continue
    }
    open ??= { b0: i, g0: j }
    if (j < m && (i >= n || lcs[i][j + 1] >= lcs[i + 1][j])) j++
    else i++
  }
  if (open) out.push({ ...open, b1: i, g1: j })
  return out
}

// changesPage reads a book's Changes page: its change sections (each level-2
// heading that starts with a change id: {id, title, slug, line}) and its
// removed-page marks ({change, path, line}).
export function changesPage (source) {
  const tree = parsePage(source)
  const slugger = new GithubSlugger()
  const sections = []
  const removed = []
  walk(tree, (node) => {
    if (node.type === 'heading') {
      const title = text(node).trim()
      const slug = slugger.slug(text(node))
      const id = node.depth === 2 && ID.exec(title)?.[0]
      if (id) sections.push({ id, title, slug, line: node.position.start.line })
    } else if (isChange(node, 'leafDirective') && node.attributes?.removed) {
      removed.push({ change: node.attributes.id, path: posix.normalize(node.attributes.removed), line: node.position.start.line })
    }
  })
  return { sections, removed }
}

// compareBook compares every page of a book's goal catalog with the compared
// version's (base), and checks the marks against goal's Changes page. It
// returns
//   {unmarked,
//    changes: [{id, title, slug, sites: [site], removed: [path]}], in the
//      Changes page's order, then the change Not marked when unmarked is
//      'show' and a difference has no mark,
//    sites: [{file, anchor, change, n, of, title, line, offset}], in nav order,
//    pages: Map<path, {status, sites, blocks, removed, messages}>, each page
//      that differs, with comparePage's results,
//    removed: [{change, path}], the removed pages,
//    messages: [{level, file, line, message}]}
// messages are the book's: a mark that names no section of the Changes page, a
// section with no site, and a removed page with no mark. Each page's own
// (a difference with no mark) are in pages, and render() reports them too.
// With unmarked 'show', a difference with no mark is the change Not marked,
// and the book's messages are warnings.
export function compareBook (goal, base, { unmarked = 'error' } = {}) {
  if (!UNITS.includes(unmarked)) throw new Error(`changes: unmarked must be error or show, not ${unmarked}`)
  const show = unmarked === 'show'
  const messages = []
  const report = (file, line, message) => messages.push({ level: show ? 'warning' : 'error', file, line, message })
  const changes = goal.pages.get(CHANGES)
  const { sections, removed: removedMarks } = changes ? changesPage(changes.text) : { sections: [], removed: [] }
  const named = new Set(sections.map((s) => s.id))
  const pages = new Map()
  const sites = []
  for (const [path, page] of goal.pages) {
    if (path === CHANGES) continue
    const r = comparePage(page.text, base.pages.get(path)?.text ?? null, { unmarked })
    for (const m of r.marks) {
      if (!named.has(m.id)) report(path, m.line, `the mark ${m.id} names no section of ${CHANGES}`)
    }
    if (!r.status) continue
    pages.set(path, { status: r.status, sites: r.sites, blocks: r.blocks, removed: r.removed, messages: r.messages.map((m) => ({ ...m, file: path })) })
    for (const s of r.sites) sites.push({ file: path, anchor: s.anchor, change: s.change, title: page.title ?? path, line: s.line, offset: s.offset })
  }
  for (const m of removedMarks) {
    if (!named.has(m.change)) report(CHANGES, m.line, `the mark ${m.change} names no section of ${CHANGES}`)
  }
  const removed = []
  for (const path of base.pages.keys()) {
    if (path === CHANGES || goal.pages.has(path)) continue
    const mark = removedMarks.find((m) => m.path === path)
    if (mark) removed.push({ change: mark.change, path })
    else if (show) removed.push({ change: UNMARKED, path })
    else report(CHANGES, 1, `${path} is only in the compared version: list it with ::change{id=<change> removed=${path}} in its change's section`)
  }
  const rank = navRank(goal)
  sites.sort((a, b) => rank(a.file) - rank(b.file) || a.file.localeCompare(b.file) || a.offset - b.offset)
  const byChange = new Map()
  for (const s of sites) byChange.set(s.change, [...(byChange.get(s.change) ?? []), s])
  for (const list of byChange.values()) list.forEach((s, i) => Object.assign(s, { n: i + 1, of: list.length }))
  const list = sections.map((s) => ({
    ...s,
    sites: byChange.get(s.id) ?? [],
    removed: removed.filter((r) => r.change === s.id).map((r) => r.path)
  }))
  if (!changes && (sites.length || removed.length)) report(CHANGES, 1, `the book differs from the version it is compared with, but has no ${CHANGES}`)
  for (const s of list) {
    if (!s.sites.length && !s.removed.length) report(CHANGES, s.line, `${s.id} has no change site: if it shipped, drop its section`)
  }
  const notMarked = { id: UNMARKED, title: 'Not marked', slug: 'not-marked', sites: byChange.get(UNMARKED) ?? [], removed: removed.filter((r) => r.change === UNMARKED).map((r) => r.path) }
  if (notMarked.sites.length || notMarked.removed.length) list.push(notMarked)
  return { unmarked, changes: list, sites, pages, removed, messages }
}

// navRank returns a function from a page's path to its place in the book's nav,
// after every listed page when it isn't listed.
function navRank (catalog) {
  const order = new Map()
  const visit = (items) => {
    for (const item of items) {
      if (item.path && !order.has(item.path)) order.set(item.path, order.size)
      visit(item.items ?? [])
    }
  }
  for (const nav of catalog.nav ?? []) visit(nav.items)
  return (path) => order.get(path) ?? order.size
}
