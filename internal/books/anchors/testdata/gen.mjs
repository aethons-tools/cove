// gen.mjs: writes the golden files anchors' tests compare the Go code with,
// from protophor's own code, the pinned copy in third_party/protophor/:
//
//   markdown/<case>.tree   each page's directive tree (tree.mjs)
//   markdown/<case>.inlines   its inline nodes (inlines.mjs)
//   markdown/<case>.json   its anchors, stripped text and hashes
//   requests/<case>.json   a request.yml read, as request "ME"
//   golden/<tree>.json     a repository tree loaded, analyzed and overlaid
//   golden/cove-metafore-inlines.json   the inline nodes of each of its pages
//
// The trees are protophor's request fixtures, read in place, and
// cove-metafore.tar.gz, a snapshot of cove's metafore/ (its .md and .yml
// files). Offsets are UTF-8 bytes, as Go has them. Run it from the
// repository's root once third_party/protophor/ has its packages
// (`cd third_party/protophor && ../../scripts/npm-ci.sh`):
//
//   node internal/books/anchors/testdata/gen.mjs
import { execFileSync } from 'node:child_process'
import crypto from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { tree } from './tree.mjs'
import { inlines } from './inlines.mjs'
import { analyze, enclosedHash, findAnchors, load, pageHash, parseRequest, strip } from '../../../../third_party/protophor/bookbuild/requests/model.js'
import { overlay } from '../../../../third_party/protophor/bookbuild/requests/overlay.js'

const here = path.dirname(fileURLToPath(import.meta.url))
const fixtures = path.join(here, '../../../../third_party/protophor/bookbuild/test')
const TREES = ['fixture-requests', 'fixture-requests-overlay', 'fixture-requests-apply', 'fixture-requests-check']

const write = (file, value) => fs.writeFileSync(path.join(here, file), typeof value === 'string' ? value : JSON.stringify(value, null, 1) + '\n')

// bytes returns a function mapping text's UTF-16 offsets to UTF-8 ones.
function bytes (text) {
  const at = new Array(text.length + 1)
  let b = 0
  for (let i = 0; i < text.length; i++) {
    at[i] = b
    const c = text.codePointAt(i)
    b += c < 0x80 ? 1 : c < 0x800 ? 2 : c < 0x10000 ? 3 : 4
    if (c >= 0x10000) at[++i] = b
  }
  at[text.length] = b
  return (o) => at[o]
}

const digest = (text) => 'sha256:' + crypto.createHash('sha256').update(text).digest('hex')

// anchorsOf returns what the Go code works out for a page or a slot's text.
function anchorsOf (text, full) {
  const { anchors, problems } = findAnchors(text)
  const b = bytes(text)
  const stripped = strip(text, anchors)
  return {
    anchors: anchors.map((a) => ({
      req: a.req,
      id: a.id,
      kind: a.kind,
      form: a.form,
      start: b(a.start),
      end: b(a.end),
      inner: a.inner && { start: b(a.inner.start), end: b(a.inner.end) },
      line: a.line,
      within: a.within
    })),
    problems,
    strip: full ? stripped : digest(stripped),
    pageHash: pageHash(text),
    enclosed: anchors.map((a) => enclosedHash(text, anchors, a))
  }
}

const textOrNull = (v) => (typeof v === 'string' ? v : v === null ? '' : null)

function requestOf (r) {
  if (!r) return null
  return {
    id: r.id,
    title: typeof r.title === 'string' ? r.title : '',
    changelog: typeof r.changelog === 'string' ? r.changelog : '',
    standing: r.standing,
    after: r.after.map((a) => (typeof a === 'string' ? a : '')),
    removes: [...r.removes].map(([page, hash]) => [page, typeof hash === 'string' ? hash : '']),
    // A field that isn't text is null here, or '' when it is null in YAML.
    slots: [...r.slots].map(([id, s]) => [id, {
      ...(s.anchored !== undefined && { anchored: textOrNull(s.anchored) }),
      ...(s.text !== undefined && { text: textOrNull(s.text) })
    }]),
    files: r.files
  }
}

function treeGolden (root, full) {
  const loaded = load(root)
  const out = {
    load: {
      problems: loaded.problems,
      broken: [...loaded.broken].sort(),
      requests: Object.fromEntries([...loaded.requests].map(([id, r]) => [id, requestOf(r)]))
    },
    pages: {},
    slots: {}
  }
  for (const [page, text] of [...loaded.pages].sort()) out.pages[page] = anchorsOf(text, full)
  for (const [id, r] of [...loaded.requests].sort()) {
    for (const [slot, s] of r.slots) if (typeof s.text === 'string') out.slots[`${id}/${slot}`] = anchorsOf(s.text, full)
  }
  const analyzed = analyze(loaded)
  out.analyze = {
    problems: analyzed.problems,
    states: Object.fromEntries([...analyzed.states].map(([id, s]) => [id, {
      ...s,
      stale: s.stale.map((x) => ({ ...x, actual: x.actual ?? '' }))
    }]))
  }
  const text = (t) => (full ? t : digest(t))
  out.overlay = {}
  const ids = ['all', ...[...loaded.requests.keys(), ...loaded.broken].sort(), 'NOPE-1']
  for (const id of ids) {
    const o = overlay(root, id === 'all' ? 'all' : [id])
    out.overlay[id] = {
      pages: Object.fromEntries([...o.pages].sort().map(([p, t]) => [p, text(t)])),
      marked: Object.fromEntries([...o.marked].sort().map(([p, t]) => [p, text(t)])),
      files: [...o.files.keys()].sort(),
      applied: o.applied,
      left: o.left,
      changes: Object.fromEntries([...o.changes].map(([r, c]) => [r, {
        changed: c.changed,
        added: c.added,
        removed: c.removed.map((x) => ({ page: x.page, text: text(x.text) }))
      }]))
    }
  }
  return out
}

for (const f of fs.readdirSync(path.join(here, 'markdown')).filter((f) => f.endsWith('.md')).sort()) {
  const text = fs.readFileSync(path.join(here, 'markdown', f), 'utf8')
  const name = f.replace(/\.md$/, '')
  write(`markdown/${name}.tree`, tree(text))
  write(`markdown/${name}.inlines`, inlines(text))
  write(`markdown/${name}.json`, anchorsOf(text, true))
}

for (const f of fs.readdirSync(path.join(here, 'requests')).filter((f) => f.endsWith('.yml')).sort()) {
  const parsed = parseRequest('ME', fs.readFileSync(path.join(here, 'requests', f), 'utf8'))
  write(`requests/${f.replace(/\.yml$/, '')}.json`, { request: requestOf(parsed.request), problems: parsed.problems })
}

fs.mkdirSync(path.join(here, 'golden'), { recursive: true })
for (const t of TREES) write(`golden/${t}.json`, treeGolden(path.join(fixtures, t), true))

const cove = fs.mkdtempSync(path.join(os.tmpdir(), 'cove-metafore-'))
try {
  execFileSync('tar', ['-xzf', path.join(here, 'cove-metafore.tar.gz'), '-C', cove])
  write('golden/cove-metafore.json', treeGolden(cove, false))
  // Each page's inline nodes, as digests.
  const pages = {}
  const walk = (dir) => {
    for (const e of fs.readdirSync(dir, { withFileTypes: true }).sort((x, y) => (x.name < y.name ? -1 : 1))) {
      const f = path.join(dir, e.name)
      if (e.isDirectory()) walk(f)
      else if (e.name.endsWith('.md')) pages[path.relative(cove, f).split(path.sep).join('/')] = digest(inlines(fs.readFileSync(f, 'utf8')))
    }
  }
  walk(cove)
  write('golden/cove-metafore-inlines.json', pages)
} finally {
  fs.rmSync(cove, { recursive: true, force: true })
}
