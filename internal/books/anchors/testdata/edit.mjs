// edit.mjs: writes edit/golden.json.gz, the writer's results that edit_test.go
// compares the Go writer with, from protophor's own requests/edit.js:
// placeAnchor, dropAnchor and reanchor on the cases of protophor's
// requests-edit.test.js and a sweep of spans over the markdown cases, and
// writeRequest on requests. Offsets are UTF-8 bytes, as Go has them. Run it
// from the repository's root, as gen.mjs is run:
//
//   node internal/books/anchors/testdata/edit.mjs
import crypto from 'node:crypto'
import fs from 'node:fs'
import path from 'node:path'
import zlib from 'node:zlib'
import { fileURLToPath } from 'node:url'
import { Refusal, dropAnchor, placeAnchor, reanchor, writeRequest } from '../../../../third_party/protophor/bookbuild/requests/edit.js'
import { strip } from '../../../../third_party/protophor/bookbuild/requests/model.js'

const here = path.dirname(fileURLToPath(import.meta.url))
// digest is a short digest of a text the sweep placed.
const digest = (text) => crypto.createHash('sha256').update(text).digest('hex').slice(0, 16)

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

// run returns fn's result, or its refusal's reasons.
function run (fn) {
  try {
    return { ok: fn() }
  } catch (e) {
    if (!(e instanceof Refusal)) throw e
    return { refused: e.reasons }
  }
}

const PAGE = `---
summary: A page
---
# Releases

Each release has *ship notes* and a tag.
It ships on Fridays.

* One item
* Two items

| a | b |
|---|---|
| c | d |

\`\`\`sh
just release
\`\`\`

Run \`just ship\` to ship.
`

const places = []
// textIndex numbers the texts placed in, which golden.json lists once.
const textIndex = new Map()
// place records placeAnchor on text, and dropAnchor and reanchor on what it
// placed; full keeps the texts, else their digests.
function place (text, req, slot, kind, start, end, full = true) {
  const b = bytes(text)
  const got = run(() => placeAnchor(text, { req, slot, kind, start, end }))
  const keep = (t) => (full ? t : digest(t))
  if (!textIndex.has(text)) textIndex.set(text, textIndex.size)
  const out = { text: textIndex.get(text), req, slot, kind, start: b(start) ?? start, end: b(end ?? start) ?? end }
  if (got.refused) {
    out.refused = got.refused
  } else {
    const r = got.ok
    out.placed = { text: keep(r.text), anchored: r.anchored ?? '', form: r.form }
    const dropped = run(() => dropAnchor(r.text, req, slot))
    out.dropped = dropped.refused ? { refused: dropped.refused } : { text: keep(dropped.ok) }
    const re = run(() => reanchor(r.text, req, slot))
    out.reanchor = re.refused ? { refused: re.refused } : { hash: re.ok }
  }
  places.push(out)
}
const span = (text, part) => {
  const start = text.indexOf(part)
  if (start < 0) throw new Error(`${part} isn't in the text`)
  return [start, start + part.length]
}

// The cases of requests-edit.test.js.
place(PAGE, 'COV-9', '1', 'change', ...span(PAGE, 'and a tag'))
place(PAGE, 'COV-9', '1', 'change', ...span(PAGE, 'notes* and'))
place(PAGE, 'COV-9', '2', 'change', span(PAGE, 'on Fridays')[0], span(PAGE, 'One')[1])
place('Before.\nKeep this.\n', 'COV-9', '3', 'delete', 0, 3)
{
  const text = 'Intro.\n\n:::note\nA note.\n:::\n\nAfter.\n'
  place(text, 'COV-9', '1', 'change', ...span(text, 'Intro.\n\n:::note'))
}
place(PAGE, 'COV-9', '4', 'insert', span(PAGE, ' and a tag')[0])
place('One.\n\nTwo.\n', 'COV-9', '5', 'insert', 5)
place('One.\n\nTwo.\n', 'COV-9', '5', 'insert', 11)
place('', 'COV-9', '5', 'insert', 0)
for (const part of ['A page', '| c', 'release\n```', 'ship` to']) place(PAGE, 'COV-9', '1', 'change', ...span(PAGE, part))
place(PAGE, 'COV-9', '1', 'insert', span(PAGE, 'just ship')[0] + 2)
{
  const text = 'Keep :mf-change[this text]{req=COV-1 id=1} and :mf-change[that]{req=COV-9 id=1} here.\n'
  const [s1, e1] = span(text, 'this text')
  const [s2] = span(text, 'that')
  place(text, 'COV-9', '2', 'change', s1 + 1, e1 - 1)
  place(text, 'COV-9', '2', 'insert', s1 + 1)
  place(text, 'COV-9', '2', 'change', 0, s1 + 2)
  place(text, 'COV-9', '2', 'change', 0, span(text, ' and')[0])
  place(text, 'COV-9', '2', 'change', s2, s2 + 2)
  place(text, 'COV-9', '2', 'change', span(text, ' and')[1], text.indexOf(' here'))
  place(text, 'COV-9', '1', 'change', 0, 4)
  const block = 'One.\n\n:::mf-delete{req=COV-1 id=2}\nGone.\n:::\n\nTwo.\n'
  place(block, 'COV-9', '1', 'change', 0, block.length)
  place(block, 'COV-9', '1', 'delete', ...span(block, 'One.\n\n:::mf'))
}
place('Text.\n', 'A', '1', 'change', 1, 1)
place('Text.\n', 'A', '1', 'move', 0, 1)
place('Text.\n', 'A', '1', 'change', 0, 99)
place('a ] b\n', 'A', '1', 'change', 0, 5)
place('- a\n- b\n', 'A', '1', 'insert', 4)
for (const [text, start] of [
  ['see [a](http://x.com) ok', 12], ['**bold** x', 1], ['a <http://x.com> b', 7], ['a <span class="x">b</span>', 8],
  ['a &amp; b', 4], ['[foo][bar] x\n\n[bar]: http://x\n', 7], ['a \\* b', 3], ['**bold** x', 4], ['[a](http://x.com)', 2]
]) place(text, 'A', '1', 'insert', start)
place('Text.\n', 'A "&" B', 'x y', 'change', 0, 4)
for (const [text, kind, s, e] of [
  [PAGE, 'change', ...span(PAGE, 'and a tag')],
  [PAGE, 'change', span(PAGE, 'Each')[0], span(PAGE, 'One')[1]],
  [PAGE, 'delete', ...span(PAGE, 'Run')],
  [PAGE, 'delete', ...span(PAGE, 'One item')],
  [PAGE, 'insert', span(PAGE, ' and a tag')[0]],
  ['One.\n\nTwo.', 'change', 6, 10],
  ['One.\n\nTwo.', 'delete', 0, 10],
  ['A.\n\n\nB.\n', 'insert', 4],
  ['\n\nOne.\n', 'insert', 0],
  ['A.\n\n  \nB.\n', 'delete', 7, 9],
  ['A.\r\n\r\nB.\r\n\r\nC.\r\n', 'delete', 6, 8],
  ['A.\r\n\r\nB.\r\n', 'insert', 4],
  ['A.\r\n\r\nB.\r\n', 'change', 0, 8],
  ['# H\nPara.\n', 'delete', 4, 9],
  ['A.\r\n\r\nB.\r\n', 'delete', 6, 8]
]) place(text, 'COV-9', '1', kind, s, e)

// A sweep: spans and points over each markdown case, and the case with its
// anchors stripped, kept as digests.
const KINDS = ['change', 'delete', 'insert']
const sweep = []
for (const f of fs.readdirSync(path.join(here, 'markdown')).filter((f) => f.endsWith('.md')).sort()) {
  const text = fs.readFileSync(path.join(here, 'markdown', f), 'utf8')
  sweep.push([text, 30], [strip(text), 80])
}
for (const [text, n] of [...sweep, [PAGE, 120]]) {
  const step = Math.max(1, Math.floor(text.length / n))
  const points = []
  for (let i = 0; i <= text.length; i += step) {
    // Not inside a surrogate pair.
    if (i > 0 && i < text.length && text.charCodeAt(i) >= 0xdc00 && text.charCodeAt(i) < 0xe000) continue
    points.push(i)
  }
  for (const [i, p] of points.entries()) {
    place(text, 'Z', 'n', 'insert', p, undefined, false)
    for (const d of [1, 3, 8]) {
      if (i + d >= points.length) continue
      for (const kind of KINDS.slice(0, 2)) place(text, 'Z', 'n', kind, p, points[i + d], false)
    }
  }
}

// writeRequest on requests, in parseRequest's shape.
const hash = (c) => `sha256:${c.repeat(64)}`
const request = (id, slots = {}, fields = {}) => ({
  id, title: `Title of ${id}`, changelog: `Changed ${id}`, standing: false, after: [], removes: new Map(), files: [], ...fields, slots: new Map(Object.entries(slots))
})
const texts = ['', 'a', 'a\n\n\n', 'trailing  \nx\n', 'x\n  \ny\n', 'tab\there\n', 'é "q" #c: z\n', '- [ ] a\n', '  \n', ' ', '\n  x\n',
  'two\nlines', 'ten\n', '  indented\n', 'a\n\nb\n', '\n\na\n', 'x\u0007y\n', 'a long line that goes on and on, more than forty characters\n  \nwith a blank line of spaces\n',
  'ends with spaces  ', 'line\n  \n', '\ttab first\n', 'unicode ü ✓ 😀\n', '"quoted"\n', "it's\n", '---\nfront\n', '# heading\n\n* list\n']
const scalars = ['plain', 'Spec board: requests', 'The board writes `requests`', 'true', 'null', '', '123', '1.5', '0x1F', '-', '- x', '#hash', 'a #b',
  'colon:', 'x: y', '"dq"', "'sq'", 'both "d" and \'s\'', '@at', '%pc', '---x', 'é', 'a  b', ' lead', 'trail ', '[x]', '{x}', '*star', '&amp', '!bang', '|pipe', '>gt', '?q', '? q', 'a,b']
const requests = [
  request('COV-2', {
    10: { text: 'ten\n' },
    2: { anchored: hash('a'), text: 'two\nlines' },
    x: { anchored: hash('b') },
    1: { text: '  indented\n' }
  }, { standing: true, after: ['COV-1'], removes: new Map([['architecture/old.md', hash('c')]]) }),
  request('COV-3', Object.fromEntries(texts.map((t, i) => [String(i + 1), { text: t }]))),
  request('COV-4', { 1: { anchored: 'sha256:nope' } }),
  request('COV-4', {}, { after: ['COV-4'] }),
  ...scalars.map((s, i) => request(`S-${i}`, { [s || 'empty']: { text: s } }, { title: s || 'x', changelog: s || 'x', after: s ? [s] : [], removes: s ? new Map([[s, hash('d')]]) : new Map() })),
  request('K', { 1: { text: 'a' }, 3: { text: 'b' }, 12: { text: 'c' }, x: { text: 'd' }, '01': { text: 'e' }, 'b c': { text: 'f' } }),
  request('E', {}, { title: '', changelog: 'x' }),
  request('E2', {}, { title: 'x', changelog: 'two\nlines' })
]
const writes = requests.map((r) => {
  const got = run(() => writeRequest(r))
  return {
    request: {
      id: r.id,
      title: r.title,
      changelog: r.changelog,
      standing: r.standing,
      after: r.after,
      removes: [...r.removes],
      slots: [...r.slots].map(([id, s]) => [id, s])
    },
    ...(got.refused ? { refused: got.refused } : { text: got.ok })
  }
})

fs.mkdirSync(path.join(here, 'edit'), { recursive: true })
const golden = JSON.stringify({ texts: [...textIndex.keys()], places, writes }) + '\n'
fs.writeFileSync(path.join(here, 'edit', 'golden.json.gz'), zlib.gzipSync(golden, { level: 9 }))
