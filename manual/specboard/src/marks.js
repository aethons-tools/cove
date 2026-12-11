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
import { createHash } from 'node:crypto'
import { execFile } from 'node:child_process'
import { mkdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { join, relative } from 'node:path'
import { promisify } from 'node:util'
import diff from 'fast-diff'
import { changesPage, tree } from './books.js'
import { compare } from './compare.js'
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
    const changes = pagePattern(cfg, 'changes')
    const sha = await git(wt, 'merge-base', 'HEAD', `origin/${cfg.goal}`)
    const z = (out) => out.split('\0').filter(Boolean)
    const names = new Set([
      ...z(await git(wt, 'diff', '--name-only', '--no-renames', '-z', sha)),
      ...z(await git(wt, 'ls-files', '--others', '--exclude-standard', '-z')),
      ...extra,
    ].filter((f) => PAGE.test(f)))
    for (const p of loaded.values()) if (p.topic === topic && !p.closed) names.add(p.file)
    for (const book of cfg.books) {
      const c = changesPage(wt, book)
      if (c) names.add(relative(wt, c))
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
    return { wt, cfg, change, changes, sha, pages, catalog, nav }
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
    const found = compare(c.catalog, { pages, nav: c.nav })
    const edits = []
    for (const p of pages) {
      if (p.text == null || c.changes.test(p.file)) continue
      const f = found.get(p.file)
      if (!f) continue
      const next = remark(p.text, f, c.change, { isNew: p.base == null })
      if (next !== p.text) edits.push({ file: p.file, text: next })
    }
    for (const book of c.cfg.books) {
      const cp = pages.find((p) => p.file.startsWith(book + '/') && c.changes.test(p.file))
      if (!cp?.text) continue
      const removed = pages.filter((p) => p.text == null && p.file.startsWith(book + '/')).map((p) => removedName(p.file))
      const next = removedMarks(cp.text, c.change, removed)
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
      sites: sitesOf(found, c.nav),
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
    if (!pages.some((p) => p.file === file)) return null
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

// sitesOf lists the change sites compare found, in nav order.
function sitesOf (found, nav) {
  const rank = new Map(nav.map((f, i) => [f, i]))
  const out = []
  for (const [file, f] of found) {
    for (const anchor of f.sites) {
      const m = /^change-(.+)-(\d+)$/.exec(anchor)
      out.push({ file, anchor, change: m?.[1] ?? null, n: m ? +m[2] : null, title: f.title })
    }
  }
  return out.sort((a, b) => (rank.get(a.file) ?? rank.size) - (rank.get(b.file) ?? rank.size) || a.file.localeCompare(b.file))
}
