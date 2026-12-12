// Change marks: keeps each topic's marks in step with its difference from
// goal (the topic's merge base with origin's goal), 1 s after the last edit,
// as an edit of the server's own; serves the preview's comparison
// (app.preview.compare), the page tree's flags and the Changes tab.
//
// The difference is changes.js's own, through compare.js. From what it found
// on a page, remark rewrites the page's marks (standards/README.md), each
// naming the topic's change id (topics.js): [change=<id>] on a new block, one
// on a section's heading when the section is all new, :page-change: on a new
// page (or a changed page title), change::<id>[] where text went with nothing
// in its place, and, on the book's Changes page, change::<id>[removed=<page>]
// for a removed page.
// A block that is no longer new loses this topic's mark; a new block marked
// with another change takes this topic's.
// A Markdown book's pages go through the book build's comparison
// (compareMarkdown), and remarkMarkdown and removedMarksMarkdown write its
// marks (markdown-books.adoc, "Goal's change marks") by the same rules.
import { createHash } from 'node:crypto'
import { execFile } from 'node:child_process'
import { mkdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { basename, join, relative } from 'node:path'
import { promisify } from 'node:util'
import diff from 'fast-diff'
import { changesPage, kindOf, markdownChangesPage, tree } from './books.js'
import { compare, compareMarkdown, markdown, renderCompared } from './compare.js'
import { pagePattern } from './config.js'
import { git } from './git.js'
import * as topics from './topics.js'

export const DELAY = 1000
// How often the server compares each topic anyway, for edits on disk to
// pages nobody has open (they raise no event).
export const SWEEP = 15_000
// The origin of the server's mark edits in a page's Yjs document.
export const MARKS = Symbol('marks')

const run = promisify(execFile)

// --- the marks on a page's text

// A block's metadata line: an attribute list, an anchor or a block title.
const META = (line) => /^\[.*\]\s*$/.test(line) || /^\.[^.\s]/.test(line)
const MARK_ATTR = /(^\[|,)\s*change\s*=\s*("?)([^",\]]*)\2\s*(?=,|\]\s*$)/
const PAGE_CHANGE = /^:page-change:\s*(.*?)\s*$/

// markAt is the index of the metadata line above line i that holds a change
// mark, with the change it names, or null.
function markAt (lines, i) {
  for (let j = i - 1; j >= 0 && META(lines[j]); j--) {
    const m = MARK_ATTR.exec(lines[j])
    if (m) return { j, id: m[3] }
  }
  return null
}

// metaTop is the first metadata line of the unit at line i.
function metaTop (lines, i) {
  let j = i
  while (j > 0 && META(lines[j - 1])) j--
  return j
}

// withMark is an attribute list line with its change mark set to id, or
// dropped when id is null (null when nothing else is left on the line).
function withMark (line, id) {
  if (id) return line.replace(MARK_ATTR, (_, lead) => `${lead}change=${id}`)
  const rest = line.replace(MARK_ATTR, (_, lead) => lead).replace(/^\[,\s*/, '[').replace(/,\s*\]\s*$/, ']')
  return /^\[\s*\]\s*$/.test(rest) ? null : rest
}

// remark returns text with topic's marks in step with found, what compare
// found on the page; isNew is whether the page is new in the topic.
export function remark (text, found, topic, { isNew = false } = {}) {
  const lines = text.split('\n')
  const ins = new Map() // line index → lines to insert before it
  const rep = new Map() // line index → its new text, or null to drop it
  const put = (i, ...l) => ins.set(i, [...(ins.get(i) ?? []), ...l])
  const drop = (k) => {
    rep.set(k, null)
    // No two blank lines where the line was.
    if (lines[k + 1] === '' && (k === 0 || lines[k - 1] === '') && !rep.has(k + 1)) rep.set(k + 1, null)
  }

  // :page-change: on a new page, and on a page whose title changed (a
  // title has no mark of its own).
  if (lines[0]?.startsWith('= ') || lines[0]?.startsWith(':')) {
    let end = 0
    while (end < lines.length && lines[end].trim() !== '') end++
    const at = lines.slice(0, end).findIndex((l) => PAGE_CHANGE.test(l))
    const id = at < 0 ? null : PAGE_CHANGE.exec(lines[at])[1]
    const title = lines[0].startsWith('= ') ? 1 : 0
    if (isNew) {
      if (at < 0) put(title, `:page-change: ${topic}`)
      else if (id !== topic) rep.set(at, `:page-change: ${topic}`)
    } else if (found.titleChanged) {
      if (at < 0) put(title, `:page-change: ${topic}`)
      else if (id !== topic) rep.set(at, `:page-change: ${topic}`)
    } else if (id === topic) {
      rep.set(at, null)
    }
  }

  // change::<topic>[] where text went with nothing in its place: keep the
  // ones still at such a place, drop the rest, add the missing.
  const units = found.units.map((u) => u.line).sort((a, b) => a - b)
  const nextUnit = (k) => units.find((l) => l > k + 1) ?? null
  const macro = new RegExp(`^change::${topic}\\[\\]\\s*$`)
  const want = found.gone.map((g) => g.before)
  for (const [k, line] of lines.entries()) {
    if (!macro.test(line)) continue
    const at = want.indexOf(nextUnit(k))
    if (at >= 0) want.splice(at, 1)
    else drop(k)
  }
  for (const before of want) {
    if (before == null) {
      const end = lines[lines.length - 1] === '' ? lines.length - 1 : lines.length
      put(end, ...(end > 0 && lines[end - 1].trim() !== '' ? [''] : []), `change::${topic}[]`)
      continue
    }
    // Before the unit's metadata, and before another change's mark there,
    // so the removed text is this topic's.
    let top = metaTop(lines, before - 1)
    for (let k = top - 1; k >= 0 && (lines[k] === '' || /^change::[^[]+\[\]\s*$/.test(lines[k])); k--) {
      if (lines[k] !== '') top = k
    }
    put(top, ...(top > 0 && lines[top - 1].trim() !== '' ? [''] : []), `change::${topic}[]`, '')
  }

  // [change=<topic>] on each new block or section not inside a section
  // that is all new; none of this topic's on the others.
  for (const u of found.units) {
    const i = u.line - 1
    const mark = markAt(lines, i)
    if (u.isNew && !u.covered) {
      if (!mark) put(i, `[change=${topic}]`)
      else if (mark.id !== topic) rep.set(mark.j, withMark(lines[mark.j], topic))
    } else if (mark && (u.covered || mark.id === topic)) {
      const line = withMark(lines[mark.j], null)
      if (line == null) rep.set(mark.j, null)
      else rep.set(mark.j, line)
    }
  }

  const out = []
  for (let i = 0; i <= lines.length; i++) {
    out.push(...(ins.get(i) ?? []))
    if (i === lines.length) break
    if (!rep.has(i)) out.push(lines[i])
    else if (rep.get(i) != null) out.push(rep.get(i))
  }
  return out.join('\n')
}

// removedMarks returns a Changes page's text with change::<topic>[removed=…]
// for each of removed (the names the marks use) and no other of topic's: a
// new one goes at the end of topic's section, or of the page.
export function removedMarks (text, topic, removed) {
  const lines = text.split('\n')
  const mark = new RegExp(`^change::${topic}\\[removed=(.+?)\\]\\s*$`)
  const want = new Set(removed)
  const out = []
  for (const line of lines) {
    const m = mark.exec(line)
    if (m && !want.has(m[1])) continue
    if (m) want.delete(m[1])
    out.push(line)
  }
  if (!want.size) return out.join('\n').replace(/\n{3,}/g, '\n\n')
  const add = [...want].sort().map((r) => `change::${topic}[removed=${r}]`)
  let start = out.findIndex((l, i) => l.trim() === `[#${topic}]` && /^==\s/.test(out[i + 1] ?? ''))
  if (start < 0) start = out.findIndex((l) => new RegExp(`^==\\s.*\\[#${topic}\\]|^\\[\\[${topic}\\]\\]`).test(l))
  let end = out.length
  if (start >= 0) {
    for (let i = start + 2; i < out.length; i++) {
      if (/^==\s/.test(out[i])) {
        end = i
        while (end > start && (out[end - 1].trim() === '' || /^\[.*\]\s*$/.test(out[end - 1]))) end--
        break
      }
    }
  }
  while (end > 0 && out[end - 1].trim() === '') end--
  out.splice(end, 0, '', ...add)
  return out.join('\n').replace(/\n{3,}/g, '\n\n').replace(/\n*$/, '\n')
}

// removedName is how a removed page's mark names it: its path in ROOT's
// pages, else module:path.
export function removedName (file) {
  const [, module, path] = /(?:^|\/)modules\/([^/]+)\/pages\/(.+)$/.exec(file)
  return module === 'ROOT' ? path : `${module}:${path}`
}

// --- the marks on a Markdown page's text (markdown-books.adoc, "Goal's
// change marks"): a `:::change{id=<id>}` container around each run of new or
// changed blocks, `::change{id=<id>}` where text went with nothing in its
// place, `change: <id>` in the front matter of a new page or one whose title
// changed, and on the Changes page `::change{id=<id> removed=<path>}`.

const DIRECTIVE_ATTR = /([\w-]+)=(?:"([^"]*)"|'([^']*)'|([^\s"'}]+))/g
const LEAF_LINE = /^\s{0,3}::change\{([^}]*)\}\s*$/
const FRONT_CHANGE = /^change:\s*(.*?)\s*$/

// directiveAttrs reads a directive's {...} attributes.
function directiveAttrs (text) {
  const out = {}
  for (const m of text.matchAll(DIRECTIVE_ATTR)) out[m[1]] = m[2] ?? m[3] ?? m[4]
  return out
}

const attrValue = (v) => (/^[\w./:-]+$/.test(v) ? v : `"${v.replace(/"/g, '&quot;')}"`)

// remarkMarkdown returns a Markdown page's text with topic's marks in step
// with found, what compareMarkdown found on it. Each block it found new or
// changed is this topic's (a mark naming another change is replaced), and
// each run of them goes in one container; a block it did not change keeps
// another change's mark and loses this topic's. A container the result
// keeps as it was stays as typed; the others' fences go, and new fences go
// on lines of their own with a blank line on each side.
export function remarkMarkdown (text, found, topic) {
  const { layout: l, isNew, titleChanged } = found
  const changed = new Set(found.changed)
  const nl = text.endsWith('\n')
  // A CRLF page's lines are read without their \r and written with it.
  const eol = text.includes('\r\n') ? '\r\n' : '\n'
  const lines = text.split('\n').map((x) => x.replace(/\r$/, ''))
  if (nl) lines.pop()
  const title = l.units.findIndex((u) => u.heading === 1)
  // markOf is a unit's change as the comparison reads it: its innermost
  // container's that has an id.
  const markOf = (u) => {
    for (let c = u.container; c; c = c.parent) if (c.id) return c.id
    return null
  }
  const want = l.units.map((u, i) => {
    if (isNew) return null
    if (changed.has(i)) return i === title && titleChanged ? null : topic
    const m = markOf(u)
    return m === topic ? null : m
  })

  // The runs: consecutive units of one change; another change's stay in
  // the containers they were in.
  const runs = []
  for (let i = 0; i < want.length; i++) {
    const id = want[i]
    if (!id) continue
    const last = runs.at(-1)
    if (last && last.id === id && last.end === i - 1 && (id === topic || l.units[i].container === l.units[i - 1].container)) last.end = i
    else runs.push({ id, start: i, end: i })
  }
  const kept = new Set(l.containers.filter((c) => !c.nested && c.close && c.id && c.units.length &&
    runs.some((r) => r.id === c.id && r.start === c.units[0] && r.end === c.units.at(-1) && c.units.length === r.end - r.start + 1)))

  const drop = new Set() // 0-based lines to drop
  const rep = new Map() // 0-based line → its new text
  const raw = new Map() // 0-based line → lines to insert before it as they are
  const before = new Map() // 0-based line → mark lines before it
  const after = new Map() // 0-based line → mark lines after it
  const tail = [] // mark lines at the end
  const put = (m, i, t) => m.set(i, [...(m.get(i) ?? []), t])

  for (const c of l.containers) {
    if (kept.has(c)) continue
    drop.add(c.line - 1)
    if (c.close) drop.add(c.close - 1)
  }
  for (const r of runs) {
    if (l.containers.some((c) => kept.has(c) && c.units[0] === r.start && c.units.at(-1) === r.end)) continue
    // Its fence is longer than any colon fence in the blocks it holds
    // (a note, a code block's `:::` line), so none of them closes it.
    let n = 2
    for (let i = l.units[r.start].line - 1; i < l.units[r.end].end; i++) n = Math.max(n, /^\s*(:*)/.exec(lines[i])[1].length)
    const fence = ':'.repeat(n + 1)
    put(before, l.units[r.start].line - 1, `${fence}change{id=${r.id}}`)
    put(after, l.units[r.end].end - 1, fence)
  }

  // `::change` lines: this topic's kept where text still went, the others
  // left; on a new page, none.
  const gone = isNew ? [] : [...found.removed]
  for (const leaf of l.leaves) {
    if (isNew) {
      drop.add(leaf.line - 1)
      continue
    }
    if (leaf.id !== topic || leaf.removed != null) continue
    const k = gone.indexOf(leaf.at)
    if (k >= 0) gone.splice(k, 1)
    else drop.add(leaf.line - 1)
  }
  const bodyStart = l.front ? l.front.end : 0
  for (const k of gone) {
    const mark = `::change{id=${topic}}`
    if (k === 0) {
      if (bodyStart < lines.length) put(before, bodyStart, mark)
      else tail.push(mark)
      continue
    }
    // After the unit before it and the containers it closes, so before
    // another change's mark there.
    let at = l.units[k - 1].end
    for (const c of l.containers) if (kept.has(c) && c.units.at(-1) === k - 1) at = Math.max(at, c.close)
    // A new closing fence goes first.
    const list = after.get(at - 1) ?? []
    after.set(at - 1, [...list, { leaf: mark }])
  }

  // change: in the front matter.
  const page = isNew || titleChanged ? topic : (l.front?.change === topic ? null : l.front?.change ?? null)
  if (l.front) {
    let at = -1
    for (let i = l.front.line; i < l.front.end - 1; i++) if (FRONT_CHANGE.test(lines[i])) at = i
    if (page !== (at < 0 ? null : FRONT_CHANGE.exec(lines[at])[1])) {
      if (page == null) rep.set(at, null)
      else if (at >= 0) rep.set(at, `change: ${page}`)
      else put(raw, l.front.end - 1, `change: ${page}`)
    }
  } else if (page) {
    raw.set(0, ['---', `change: ${page}`, '---'])
  }

  if (!drop.size && !rep.size && !raw.size && !before.size && !after.size && !tail.length) return text
  const res = []
  let needBlank = false
  let touched = false
  const add = (t) => {
    if (res.length && res.at(-1) !== '') res.push('')
    res.push(t)
    needBlank = true
    touched = true
  }
  for (let i = 0; i < lines.length; i++) {
    res.push(...(raw.get(i) ?? []))
    for (const t of before.get(i) ?? []) add(t)
    if (drop.has(i)) {
      touched = true
      continue
    }
    const t = rep.has(i) ? rep.get(i) : lines[i]
    if (t === null) continue
    if (t === '') {
      if (needBlank) needBlank = false
      else if (touched && (!res.length || res.at(-1) === '')) continue
      res.push('')
      continue
    }
    if (needBlank) res.push('')
    needBlank = false
    res.push(t)
    touched = false
    const next = after.get(i) ?? []
    for (const x of next.filter((x) => typeof x === 'string')) add(x)
    for (const x of next.filter((x) => typeof x !== 'string')) add(x.leaf)
  }
  for (const t of tail) add(t)
  if (touched) while (res.at(-1) === '') res.pop()
  return res.join(eol) + (nl || res.length ? eol : '')
}

// containerName is the name of the container a line's text after its
// colon fence opens, or null: as micromark-extension-directive 4.0.0 reads
// an opening fence, a name (factory-name.js), an optional [label] with
// balanced brackets and \-escapes (factory-label.js), optional {attributes}
// with quoted values (factory-attributes.js), then only spaces.
const PUNCT = /\p{P}|\p{S}/u
const SPACE = /\s/
function containerName (rest) {
  const n = [...rest]
  let i = 0
  const at = () => n[i]
  // The name: no punctuation but - and _ after its first character, and not
  // ending in either.
  if (i >= n.length || PUNCT.test(at()) || SPACE.test(at())) return null
  i++
  while (i < n.length && !SPACE.test(at()) && (!PUNCT.test(at()) || at() === '-' || at() === '_')) i++
  if (/[-_]/.test(n[i - 1])) return null
  const name = n.slice(0, i).join('')
  if (at() === '[') {
    let balance = 0
    for (i++; ; i++) {
      if (i >= n.length) return null
      if (at() === '\\' && /[[\\\]]/.test(n[i + 1] ?? '')) i++
      else if (at() === '[' && ++balance > 32) return null
      else if (at() === ']' && !balance--) break
    }
    i++
  }
  if (at() === '{') {
    i = attributesEnd(n, i + 1)
    if (i < 0) return null
  }
  return n.slice(i).every((c) => c === ' ' || c === '\t') ? name : null
}

// attributesEnd is the index past the } that ends a directive's attributes
// starting at i, or -1 when they are not attributes.
function attributesEnd (n, i) {
  const not = (c, chars) => c === undefined || chars.includes(c)
  for (;;) {
    const c = n[i]
    if (c === ' ' || c === '\t') {
      i++
    } else if (c === '#' || c === '.') {
      i++
      if (not(n[i], '"#\'.<=>`}') || SPACE.test(n[i])) return -1
      while (n[i] !== undefined && !'#.}'.includes(n[i]) && !SPACE.test(n[i])) {
        if ('"\'<=>`'.includes(n[i])) return -1
        i++
      }
    } else if (c === undefined || SPACE.test(c) || (PUNCT.test(c) && c !== '-' && c !== '_')) {
      return c === '}' ? i + 1 : -1
    } else {
      // A name, then maybe =value.
      while (n[i] !== undefined && !SPACE.test(n[i]) && (!PUNCT.test(n[i]) || '-.:_'.includes(n[i]))) i++
      while (n[i] === ' ' || n[i] === '\t') i++
      if (n[i] !== '=') continue
      i++
      while (n[i] === ' ' || n[i] === '\t') i++
      const q = n[i]
      if (not(q, '<=>`}')) return -1
      if (q === '"' || q === "'") {
        i++
        while (n[i] !== undefined && n[i] !== q) i++
        if (n[i] === undefined) return -1
        i++
        if (n[i] !== '}' && n[i] !== ' ' && n[i] !== '\t') return -1
      } else {
        while (n[i] !== '}' && n[i] !== ' ' && n[i] !== '\t') {
          if (not(n[i], '"\'<=>`')) return -1
          i++
        }
      }
    }
  }
}

// scanFences reads a Markdown page's colon containers as typed: a code
// block's lines are its text, but for a bare fence that closes a container
// the board doesn't refence (not a change), which ends the code block too,
// as micromark ends it; a container opens on a line of only its fence and
// containerName's name, label and attributes, and a bare fence closes the
// innermost container it is long enough for. It returns the page's lines,
// the change containers with a colon fence typed in them ({line, close,
// max}: 0-based lines, and the most colons in them), and open, the block
// still open at the end of the page ({line: 1-based, what}) or null. A fence
// that closes a container with another one in it still open leaves that one
// open, as the author meant to close it.
function scanFences (text) {
  const lines = text.split('\n')
  const stack = [] // open colon containers: {n, line, change, max}
  const fix = []
  let code = null // the open code fence: {char, len, line}
  let open = null
  const seen = (len) => { for (const f of stack) f.max = Math.max(f.max, len) }
  // close closes stack[k] and the containers in it at line i, a fence of len.
  const close = (k, len, i) => {
    const closed = stack.splice(k)
    const f = closed[0]
    if (closed.length > 1) open ??= { line: closed[1].line + 1, what: 'container' }
    seen(len)
    if (f.change && f.max >= f.n) {
      fix.push({ line: f.line, close: i, max: f.max })
      // A container around it is measured with its new fence.
      seen(f.max + 1)
    }
  }
  for (let i = 0; i < lines.length; i++) {
    const line = lines[i].replace(/\r$/, '')
    const colons = /^\s{0,3}(:{3,})(.*)$/.exec(line)
    const len = colons?.[1].length
    const bare = colons && /^\s*$/.test(colons[2])
    if (code) {
      const m = /^\s{0,3}(`{3,}|~{3,})\s*$/.exec(line)
      if (m && m[1][0] === code.char && m[1].length >= code.len) {
        code = null
        continue
      }
      // micromark checks each container's closing fence, outermost first,
      // before the code block in it.
      const k = bare ? stack.findIndex((f) => !f.change && f.n <= len) : -1
      if (k >= 0) {
        code = null
        close(k, len, i)
      } else if (/^\s*:{3,}/.test(line)) {
        seen(/:+/.exec(line)[0].length)
      }
      continue
    }
    // A backtick fence's info string has no backtick.
    const fence = /^\s{0,3}(?:(`{3,})[^`]*|(~{3,}).*)$/.exec(line)
    if (fence) {
      const f = fence[1] ?? fence[2]
      code = { char: f[0], len: f.length, line: i }
      continue
    }
    if (bare) {
      let k = stack.length - 1
      while (k >= 0 && stack[k].n > len) k--
      if (k >= 0) close(k, len, i)
      continue
    }
    const name = colons ? containerName(colons[2]) : null
    if (name != null) {
      seen(len)
      stack.push({ n: len, line: i, change: name === 'change', max: 0 })
    }
  }
  if (code) open ??= { line: code.line + 1, what: 'code block' }
  else if (stack.length) open ??= { line: stack.at(-1).line + 1, what: 'container' }
  return { lines, fix, open }
}

// openBlock is the code block or container a Markdown page leaves open
// (the board does not mark the page while one is): {line, what} or null.
export const openBlock = (text) => scanFences(text).open

// refenceMarkdown returns a Markdown page's text with each change
// container's fences longer than any colon fence typed in it, so a note, a
// nested container or a code block's `:::` line typed into a `:::change`
// no longer closes it early. While a block is open (openBlock: an author
// typing one), it returns null: the page is left as it is until they
// close it.
export function refenceMarkdown (text) {
  const { lines, fix, open } = scanFences(text)
  if (open) return null
  if (!fix.length) return text
  for (const { line, close, max } of fix) {
    for (const i of [line, close]) lines[i] = lines[i].replace(/:{3,}/, ':'.repeat(max + 1))
  }
  return lines.join('\n')
}

// removedMarksMarkdown returns a Markdown Changes page's text with
// `::change{id=<topic> removed=<path>}` for each of removed (paths in the
// book) and no other of topic's: a new one goes at the end of topic's
// section (its `## <topic>` heading), or of the page.
export function removedMarksMarkdown (text, topic, removed) {
  const lines = text.split('\n')
  const want = new Set(removed)
  const out = []
  let dropped = false
  for (const line of lines) {
    const m = LEAF_LINE.exec(line)
    const a = m && directiveAttrs(m[1])
    if (a && a.id === topic && a.removed != null && !want.has(a.removed)) {
      dropped = true
      continue
    }
    if (a && a.id === topic && a.removed != null) want.delete(a.removed)
    // No two blank lines where a line went.
    if (dropped && line === '' && (!out.length || out.at(-1) === '')) continue
    dropped = false
    out.push(line)
  }
  if (!want.size) return out.join('\n')
  const add = [...want].sort().map((r) => `::change{id=${topic} removed=${attrValue(r)}}`)
  const escaped = topic.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
  const start = out.findIndex((l) => new RegExp(`^##\\s+${escaped}(?![\\w-])`).test(l))
  let end = out.length
  if (start >= 0) {
    const next = out.findIndex((l, i) => i > start && /^#{1,2}\s/.test(l))
    if (next >= 0) end = next
  }
  while (end > Math.max(start + 1, 0) && out[end - 1].trim() === '') end--
  const blank = end < out.length && out[end] !== '' ? [''] : []
  out.splice(end, 0, '', ...add, ...blank)
  return out.join('\n').replace(/\n*$/, '\n')
}

// applyText turns ytext into text with the fewest changes, so the cursors
// and comments on the rest stay where they are.
function applyText (ytext, text) {
  let at = 0
  for (const [op, s] of diff(ytext.toString(), text)) {
    if (op === diff.DELETE) {
      ytext.delete(at, s.length)
    } else {
      if (op === diff.INSERT) ytext.insert(at, s)
      at += s.length
    }
  }
}

// --- the server's side

const live = (page) => page && !page.closed && !page.doc.isDestroyed

export function mount (app) {
  const { delay = DELAY, sweep = SWEEP } = app.options.marks ?? {}
  const loaded = new Map() // abs → the co-editing page (cosync.js)
  const topicsState = new Map() // topic → {timer, running, again, result, key}
  const bases = new Map() // `${sha}:${file}` → its text on goal, or null
  let tmpN = 0

  const state = (topic) => {
    if (!topicsState.has(topic)) topicsState.set(topic, { timer: null, running: null, again: false, result: null, key: null, applied: 0 })
    return topicsState.get(topic)
  }

  // baseOf is file's text at the commit sha, or null.
  async function baseOf (wt, sha, file) {
    const k = `${sha}:${file}`
    if (!bases.has(k)) {
      if (bases.size > 2000) bases.clear()
      bases.set(k, await run('git', ['show', k], { cwd: wt, maxBuffer: 64 << 20 }).then((r) => r.stdout, () => null))
    }
    return bases.get(k)
  }

  // collect is what a comparison of topic needs: its worktree, config,
  // change id, catalog and nav order, and, for each changed page and each book's Changes
  // page, its text on goal and a function that reads its text now.
  async function collect (topic, extra = []) {
    const wt = topics.worktree(app.root, topic)
    const cfg = await topics.configOf(app.root, topic)
    const change = await topics.changeOf(app.root, topic)
    const PAGE = pagePattern(cfg)
    const adocChanges = pagePattern(cfg, 'changes')
    // A Markdown book's pages: its .md files but its navs and those in
    // images/ or attachments/ (the comparison leaves out what book.yml
    // excludes).
    const md = cfg.books.filter((b) => kindOf(wt, b) === 'markdown')
    const mdChanges = new Set(md.map((b) => `${b}/changes.md`))
    const isPage = (f) => PAGE.test(f) || (md.some((b) => f.startsWith(b + '/')) && f.endsWith('.md') && basename(f) !== 'nav.md' && !/(^|\/)(images|attachments)\//.test(f))
    const changes = { test: (f) => adocChanges.test(f) || mdChanges.has(f) }
    const sha = await git(wt, 'merge-base', 'HEAD', `origin/${cfg.goal}`)
    const z = (out) => out.split('\0').filter(Boolean)
    const names = new Set([
      ...z(await git(wt, 'diff', '--name-only', '--no-renames', '-z', sha)),
      ...z(await git(wt, 'ls-files', '--others', '--exclude-standard', '-z')),
      ...extra,
    ].filter(isPage))
    for (const p of loaded.values()) if (p.topic === topic && !p.closed) names.add(p.file)
    for (const book of cfg.books) {
      const c = changesPage(wt, book)
      if (c) names.add(relative(wt, c))
      const m = markdownChangesPage(wt, book)
      if (m) names.add(relative(wt, m))
    }
    const pages = []
    for (const file of [...names].sort()) {
      const abs = join(wt, file)
      const disk = await readFile(abs, 'utf8').catch(() => null)
      const page = loaded.get(abs)
      pages.push({ file, abs, base: await baseOf(wt, sha, file), disk, page, read: () => (live(page) ? page.text.toString() : disk) })
    }
    const catalog = await app.preview.catalog(topic)
    await catalog.settled()
    if (pages.some((p) => p.disk != null && !catalog.page(p.file))) await catalog.sync()
    const nav = (await tree(wt, cfg.books)).flatMap((b) => b.items.filter((it) => it.file).map((it) => it.file))
    // The book build's comparison, for the Markdown books: when it does not
    // load, their pages go unmarked (the catalog logs why).
    const mod = catalog.markdown.size ? await markdown().catch(() => null) : null
    return { wt, cfg, change, changes, sha, pages, catalog, nav, mod }
  }

  // inputs are the compared pages: each changed one, and each Changes page.
  const inputs = (c, texts) => c.pages
    .map((p) => ({ file: p.file, base: p.base, text: texts.get(p.file) }))
    .filter((p) => p.text !== p.base || c.changes.test(p.file))
    .filter((p) => p.text != null || p.base != null)

  // pass brings the topic's marks in step and keeps what it found for the
  // tree and the Changes tab.
  async function pass (topic) {
    const s = state(topic)
    const c = await collect(topic)
    // From here to the edits, nothing waits: no edit lands between reading a
    // page and marking it.
    const texts = new Map(c.pages.map((p) => [p.file, p.read()]))
    const pages = inputs(c, texts)
    const key = createHash('sha256').update(JSON.stringify([c.sha, c.nav, pages])).digest('hex')
    if (key === s.key) return s.result
    const isMd = (f) => c.catalog.markdownDir(f) != null
    const found = compare(c.catalog, { pages: pages.filter((p) => !isMd(p.file)), nav: c.nav })
    // A Markdown page is read with its change containers' fences long
    // enough for what was typed in them.
    // A page with a code block or container still open is not marked.
    const typing = new Set()
    const mdPages = pages.filter((p) => isMd(p.file)).map((p) => {
      if (p.text == null || c.changes.test(p.file)) return p
      const text = refenceMarkdown(p.text)
      if (text == null) typing.add(p.file)
      return { ...p, text: text ?? p.text }
    })
    const md = c.mod ? compareMarkdown(c.catalog, { pages: mdPages, mod: c.mod }) : null
    const edits = []
    for (const p of pages) {
      if (p.text == null || c.changes.test(p.file)) continue
      const f = isMd(p.file) ? md?.found.get(p.file) : found.get(p.file)
      if (!f || typing.has(p.file)) continue
      const next = isMd(p.file) ? remarkMarkdown(mdPages.find((x) => x.file === p.file).text, f, c.change) : remark(p.text, f, c.change, { isNew: p.base == null })
      if (next !== p.text) edits.push({ file: p.file, text: next })
    }
    for (const book of c.cfg.books) {
      const cp = pages.find((p) => p.file.startsWith(book + '/') && c.changes.test(p.file))
      if (!cp?.text) continue
      if (isMd(cp.file) && !md) continue
      // A Markdown book's removed pages are its comparison's (its pages, not
      // what book.yml excludes).
      const next = isMd(cp.file)
        ? removedMarksMarkdown(cp.text, c.change, (md.books.get(book)?.removed ?? []).map((r) => r.path))
        : removedMarks(cp.text, c.change, pages.filter((p) => p.text == null && p.file.startsWith(book + '/')).map((p) => removedName(p.file)))
      if (next !== cp.text) edits.push({ file: cp.file, text: next })
    }
    const marked = []
    const disk = []
    for (const e of edits) {
      const p = c.pages.find((x) => x.file === e.file)
      if (live(p.page)) {
        p.page.doc.transact(() => applyText(p.page.text, e.text), MARKS)
        marked.push(e.file)
      } else {
        disk.push({ ...e, was: p.disk, abs: p.abs })
      }
    }
    const written = []
    for (const e of disk) if (await writeDisk(e)) written.push({ file: e.file, was: e.was })
    if (marked.length || written.length) app.events.emit('marked', { topic, files: marked, disk: written })
    s.result = {
      pages: Object.fromEntries(pages.filter((p) => p.text != null).map((p) => [p.file, p.base == null ? 'new' : 'changed'])),
      removed: pages.filter((p) => p.text == null).map((p) => p.file),
      sites: sitesOf(found, c.nav, md?.sites),
    }
    if (edits.length) {
      // Read the marked pages again, so the sites name the marks; a pass
      // that keeps editing is a bug, not a loop.
      s.key = null
      if (++s.applied < 3) s.again = true
      else app.log(`specboard: ${topic}: the marks did not settle`)
    } else {
      s.key = key
      s.applied = 0
    }
    return s.result
  }

  // writeDisk marks a page nobody has open, unless it changed meanwhile, and
  // returns whether it did.
  async function writeDisk ({ abs, text, was }) {
    if (await readFile(abs, 'utf8').catch(() => null) !== was) return false
    const dir = join(topics.stateDir(app.root), 'tmp')
    const tmp = join(dir, `${process.pid}.marks.${++tmpN}.tmp`)
    await mkdir(dir, { recursive: true })
    try {
      await writeFile(tmp, text)
      await rename(tmp, abs)
    } catch (err) {
      await rm(tmp, { force: true })
      throw err
    }
    return true
  }

  // run runs a pass of topic now, or after the one running.
  function runPass (topic) {
    const s = state(topic)
    clearTimeout(s.timer)
    s.timer = null
    if (s.running) {
      s.again = true
      return s.running
    }
    s.running = pass(topic)
      .catch((err) => {
        if (topics.TOPIC.test(topic)) app.log(`specboard: the marks of ${topic}: ${err.message}`)
      })
      .finally(() => {
        s.running = null
        if (s.again) {
          s.again = false
          runPass(topic)
        }
      })
    return s.running
  }

  // schedule runs a pass of topic delay after its last edit.
  function schedule (topic) {
    if (closed) return
    const s = state(topic)
    clearTimeout(s.timer)
    s.timer = setTimeout(() => runPass(topic), delay)
  }

  let closed = false
  app.events.on('page-loaded', (page) => {
    loaded.set(page.abs, page)
    page.doc.on('update', (_, origin) => { if (origin !== MARKS) schedule(page.topic) })
    page.doc.on('destroy', () => { if (loaded.get(page.abs) === page) loaded.delete(page.abs) })
  })
  for (const e of ['page-saved', 'page-added', 'page-removed', 'topic-opened']) {
    app.events.on(e, ({ topic }) => schedule(topic))
  }
  app.events.on('topic-closed', ({ topic }) => {
    clearTimeout(state(topic).timer)
    topicsState.delete(topic)
  })
  let sweeper = null
  app.events.on('server', (server) => {
    server.on('listening', () => {
      sweeper = setInterval(async () => {
        for (const t of await topics.list(app.root).catch(() => [])) if (!state(t.topic).timer) runPass(t.topic)
      }, sweep)
      sweeper.unref?.()
    })
    server.on('close', () => {
      closed = true
      clearInterval(sweeper)
      for (const s of topicsState.values()) clearTimeout(s.timer)
    })
  })

  // The preview: the open page compared with goal, as text is now, with its
  // change sites; null for a page with no difference.
  app.preview.compare = async ({ topic, file, text, diagrams }) => {
    const c = await collect(topic, [file])
    const texts = new Map(c.pages.map((p) => [p.file, p.read()]))
    texts.set(file, text)
    const pages = inputs(c, texts)
    const page = pages.find((p) => p.file === file)
    if (!page) return null
    if (c.catalog.markdownDir(file)) {
      if (!c.mod || !c.catalog.markdownPage(file)) return null
      const book = c.catalog.markdownDir(file)
      return renderCompared(c.catalog, { file, text, base: page.base, pages: pages.filter((p) => p.file.startsWith(book + '/')), diagrams })
    }
    // Only the open page and the Changes pages (for the change's name) are
    // converted: a render waits on no other page's conversion.
    const convert = pages.filter((p) => p.file === file || c.changes.test(p.file)).map((p) => p.file)
    const out = compare(c.catalog, { pages, nav: c.nav, diagrams, convert }).get(file)
    return out && { title: out.title, html: out.html }
  }

  // The tree's flags: new, changed, and the removed pages under Removed.
  app.flags = async (topic, books) => {
    const r = state(topic).result ?? await runPass(topic)
    if (!r) return books
    for (const b of books) {
      for (const it of b.items) if (it.file) it.flag = r.pages[it.file] ?? null
      const gone = r.removed.filter((f) => f.startsWith(b.book + '/'))
      if (gone.length) {
        b.items.push({ heading: 'Removed' }, ...gone.map((f) => {
          const [module, , ...rest] = f.slice(b.book.length + 1).split('/').slice(1)
          return { module, path: rest.join('/'), file: f, label: '', depth: 1, flag: 'removed', removed: true }
        }))
      }
    }
    return books
  }

  // GET the topic's changes: {pages: {file: new|changed}, removed: [file],
  // sites: [{file, anchor, change, n, title}]} in nav order.
  app.route('GET', '/api/topics/:topic/changes', async ({ params }) => {
    await app.worktree(params.topic)
    const s = state(params.topic)
    if (!s.result) await runPass(params.topic)
    if (s.running) await s.running
    return s.result ?? { pages: {}, removed: [], sites: [] }
  })
}

// sitesOf lists the change sites compare found, and more (compareMarkdown's),
// in nav order.
function sitesOf (found, nav, more = []) {
  const rank = new Map(nav.map((f, i) => [f, i]))
  const out = []
  for (const [file, f] of found) {
    for (const anchor of f.sites) {
      const m = /^change-(.+)-(\d+)$/.exec(anchor)
      out.push({ file, anchor, change: m?.[1] ?? null, n: m ? +m[2] : null, title: f.title })
    }
  }
  out.push(...more)
  return out.sort((a, b) => (rank.get(a.file) ?? rank.size) - (rank.get(b.file) ?? rank.size) || a.file.localeCompare(b.file))
}
