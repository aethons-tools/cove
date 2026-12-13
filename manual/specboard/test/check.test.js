import assert from 'node:assert/strict'
import { existsSync, mkdirSync, readdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { EventEmitter } from 'node:events'
import { check, dedupe, inWorker, lineAt, lineStart, parseAudit, parseBuild, parseVale, placer, requestFindings, run, sourceAt, tooling, toMarked } from '../src/check.js'
import { createApp } from '../src/server.js'
import * as requests from '../src/requests.js'
import { fixture, git, hash } from './fixture.js'

const PAGE = 'metafore/books/architecture/manual.md'
const YML = 'metafore/requests/COV-1/request.yml'

// What scripts/vale.sh printed, colours and all.
const VALE = [
  'vale: checking 2 page(s)',
  '',
  ' \x1b[4mdocs/modules/ROOT/pages/manual-specboard.adoc\x1b[0m',
  ' 171:1   \x1b[33mwarning\x1b[0m     Try to avoid using first-person plural like \'We\'.  Google.We          ',
  ' 171:4   \x1b[33mwarning\x1b[0m     Avoid using \'will\'.                                Google.Will        ',
  ' 175:10  \x1b[34msuggestion\x1b[0m  Use parentheses judiciously.                       Google.Parens      ',
  '',
  ' manual/modules/ROOT/pages/x.adoc',
  ' 4:9   error       Use \'for example\' instead of \'e.g.\'.  Google.Latin        ',
  '',
  '✖ 1 error, 2 warnings and 1 suggestion in 2 files.',
].join('\n')

test('parseVale: errors and warnings at their file, line and column; no suggestions', () => {
  assert.deepEqual(parseVale(VALE), [
    { tool: 'vale', level: 'warning', file: 'docs/modules/ROOT/pages/manual-specboard.adoc', line: 171, column: 1, message: 'Google.We: Try to avoid using first-person plural like \'We\'.' },
    { tool: 'vale', level: 'warning', file: 'docs/modules/ROOT/pages/manual-specboard.adoc', line: 171, column: 4, message: 'Google.Will: Avoid using \'will\'.' },
    { tool: 'vale', level: 'error', file: 'manual/modules/ROOT/pages/x.adoc', line: 4, column: 9, message: 'Google.Latin: Use \'for example\' instead of \'e.g.\'.' },
  ])
  assert.deepEqual(parseVale('vale: no pages to check\n'), [])
})

// What docs_audit.py printed.
const AUDIT = [
  'WARN  modules/ROOT/pages/DEVELOPMENT.adoc: 364 lines exceeds leaf budget of 200 — split candidate',
  'WARN  duplicated line in [modules/ROOT/pages/a.adoc, modules/ROOT/pages/b.adoc] — link to one owner instead:',
  '    Some line that both pages hold…',
  'ERROR modules/ROOT/pages/manual-specboard.adoc: dangling link -> nowhere-at-all.adoc',
  'ERROR modules/ROOT/pages/new.adoc: missing required field \'read_when\'',
  'ERROR modules/ROOT/pages/lost.adoc: orphan — not reachable from INDEX.adoc',
  '',
  '140 docs checked — 3 error(s), 2 warning(s).',
].join('\n')

test('parseAudit: each error and warning, a dangling link at its line', async () => {
  const read = async (f) => f === 'docs/modules/ROOT/pages/manual-specboard.adoc' ? '= S\n\nText.\nSee xref:nowhere-at-all.adoc[] for more.\n' : null
  assert.deepEqual(await parseAudit(AUDIT, { read }), [
    { tool: 'docs audit', level: 'warning', file: 'docs/modules/ROOT/pages/DEVELOPMENT.adoc', line: null, message: '364 lines exceeds leaf budget of 200 — split candidate' },
    { tool: 'docs audit', level: 'warning', file: null, line: null, message: 'duplicated line in [modules/ROOT/pages/a.adoc, modules/ROOT/pages/b.adoc] — link to one owner instead: Some line that both pages hold…' },
    { tool: 'docs audit', level: 'error', file: 'docs/modules/ROOT/pages/manual-specboard.adoc', line: 4, message: 'dangling link -> nowhere-at-all.adoc' },
    { tool: 'docs audit', level: 'error', file: 'docs/modules/ROOT/pages/new.adoc', line: 1, message: 'missing required field \'read_when\'' },
    { tool: 'docs audit', level: 'error', file: 'docs/modules/ROOT/pages/lost.adoc', line: null, message: 'orphan — not reachable from INDEX.adoc' },
  ])
})

test('parseBuild: the book build\'s errors and warnings, with their places', () => {
  const out = [
    'not JSON',
    JSON.stringify({ level: 'error', file: 'docs/INDEX.md', line: 7, page: 'docs/INDEX.md', message: 'link to a page that isn\'t there: gone.md' }),
    JSON.stringify({ level: 'warning', file: YML, line: 11, page: PAGE, req: 'COV-1', slot: '2', slotLine: 3, message: 'w' }),
    JSON.stringify({ level: 'info', file: 'docs/x.md', line: 1, message: 'fine' }),
  ].join('\n')
  assert.deepEqual(parseBuild(out), [
    { tool: 'book build', level: 'error', file: 'docs/INDEX.md', line: 7, page: 'docs/INDEX.md', message: 'link to a page that isn\'t there: gone.md' },
    { tool: 'book build', level: 'warning', file: YML, line: 11, page: PAGE, req: 'COV-1', slot: '2', slotLine: 3, message: 'w' },
  ])
})

test('requestFindings: those about the request, a decision as a warning, and any error', () => {
  const found = [
    { level: 'decision', code: 'stale', req: 'COV-1', slot: '1', file: PAGE, line: 9, message: 'slot 1 is stale' },
    { level: 'decision', code: 'stale', req: 'COV-2', slot: '1', file: PAGE, line: 3, message: 'theirs' },
    { level: 'error', code: 'bad-yml', req: 'COV-3', file: 'metafore/requests/COV-3/request.yml', line: 1, message: 'broken' },
    { level: 'info', code: 'after-blocked', req: 'COV-1', file: YML, line: 4, message: 'waits' },
  ]
  assert.deepEqual(requestFindings(found, 'COV-1'), [
    { tool: 'request check', level: 'warning', file: PAGE, line: 9, message: 'stale: slot 1 is stale', req: 'COV-1', slot: '1' },
    { tool: 'request check', level: 'error', file: 'metafore/requests/COV-3/request.yml', line: 1, message: 'bad-yml: broken', req: 'COV-3' },
  ])
})

test('lineStart, lineAt, toMarked and sourceAt', () => {
  assert.equal(lineStart('a\nbc\nd', 3), 5)
  assert.equal(lineStart('a\n', 9), 2)
  assert.equal(lineAt('a\nbc\nd', 5), 3)
  assert.equal(lineAt('a\nbc\nd', 4), 2)
  // An offset of the text goes to its character in the marked text, past the markers.
  const at = toMarked('one\ntwo\n', 'one\n::m{x}\ntwo\n::end\n')
  assert.equal(at(4), 11)
  assert.equal(at(0), 0)
  // A marker has no source: the first character after it that has one.
  const map = [{ len: 3, src: 'p', from: 0, n: 3 }, { len: 4, src: null, from: 0, n: 4 }, { len: 5, src: 's:COV-1/2', from: 7, n: 5 }]
  assert.deepEqual(sourceAt(map, 1), { src: 'p', from: 1 })
  assert.deepEqual(sourceAt(map, 4), { src: 's:COV-1/2', from: 7 })
  assert.deepEqual(sourceAt(map, 9), { src: 's:COV-1/2', from: 9 })
  assert.equal(sourceAt(map, 12), null)
})

test('dedupe drops what is reported twice and sorts by file and line', () => {
  const a = { tool: 'book build', level: 'error', file: 'b.md', line: 3, message: 'x' }
  const c = { tool: 'vale', level: 'error', file: 'a.md', line: 9, message: 'y' }
  assert.deepEqual(dedupe([{ tool: 'check', file: null, line: null, message: 'z' }, a, { ...a }, c]), [
    c, a, { tool: 'check', file: null, line: null, message: 'z' },
  ])
})

// REQUEST is COV-1 with a second slot, which inserts two paragraphs
// after the steps, the second with a link to a page that isn't there:
// lines 9 to 11 of request.yml are the slot's text.
const REQUEST = `title: One step
changelog: The manual counts its steps
slots:
  1:
    anchored: ${hash('one')}
    text: two
  2:
    text: |
      A new paragraph.

      See [](gone.md).
`
const MANUAL = '---\nsummary: The manual.\n---\n# Manual\n\n## Steps\n\nFirst :mf-change[one]{req=COV-1 id=1} step.\n\n::mf-insert{req=COV-1 id=2}\n\nLast.\n'

// checked opens COV-1 with its second slot, uncommitted, and fakes the
// tools: the request tooling and git run for real, and the book build is the
// command options.check.build names.
async function checked (t, { yml = 'checks:\n  vale: scripts/vale.sh\n  audit: {path: metafore/books/architecture}\n' } = {}) {
  const { root } = fixture(t, { yml })
  await requests.open(root, 'COV-1')
  const wt = requests.worktree(root, 'COV-1')
  writeFileSync(join(wt, PAGE), MANUAL)
  writeFileSync(join(wt, YML), REQUEST)
  const calls = []
  const exec = async (cmd, args, opts) => {
    if (cmd === 'git') return run(cmd, args, opts)
    calls.push({ cmd, args, cwd: opts.cwd })
    if (cmd === '/build') return { code: 1, stdout: JSON.stringify({ level: 'error', file: YML, line: 11, page: PAGE, req: 'COV-1', slot: '2', slotLine: 3, pageLine: 10, place: 's:COV-1/2:25', message: 'link to a page that isn\'t there: gone.md' }) + '\n', stderr: '' }
    if (cmd.endsWith('/vale.sh')) {
      // Vale sees the page applied, in a folder of its book: line 11 is the
      // slot's first, line 15 the page's own last.
      calls.at(-1).text = readFileSync(join(opts.cwd, args[0]), 'utf8')
      return { code: 1, stdout: ` ${args[0]}\n 11:3  warning  Avoid 'new'.  Jam.New\n 15:1  error  Too short.  Jam.Short\n 7:1  suggestion  Hm.  Jam.Hm\n`, stderr: '' }
    }
    if (cmd === 'python3') return { code: 1, stdout: 'ERROR manual.md: dangling link -> x.md\nWARN  INDEX.md: weak read_when trigger\n', stderr: '' }
    return { code: 127, stdout: '', stderr: `no ${cmd}` }
  }
  return { root, wt, exec, calls }
}

test('check runs each tool in the request\'s worktree and places their findings', async (t) => {
  const { root, wt, exec, calls } = await checked(t)
  const before = [git(wt, 'status', '--porcelain'), git(wt, 'rev-parse', 'HEAD')]
  // A folder for Vale that an earlier Check left goes.
  mkdirSync(join(wt, 'metafore/books/help/.specboard-check-0000'))
  writeFileSync(join(wt, 'metafore/books/help/.specboard-check-0000/index.md'), 'left\n')
  const findings = await check({ root, id: 'COV-1', exec, build: ['/build', 'build'] })
  assert.deepEqual(findings, [
    // Vale's finding in the slot's text goes to the slot's line; the one
    // on the page's own text to the page's line.
    { tool: 'vale', level: 'warning', file: YML, line: 9, page: PAGE, req: 'COV-1', slot: '2', slotLine: 1, pageLine: 10, place: 's:COV-1/2:2', message: 'Jam.New: Avoid \'new\'.' },
    { tool: 'book build', level: 'error', file: YML, line: 11, page: PAGE, req: 'COV-1', slot: '2', slotLine: 3, pageLine: 10, place: 's:COV-1/2:25', message: 'link to a page that isn\'t there: gone.md' },
    { tool: 'vale', level: 'error', file: PAGE, line: 12, page: PAGE, place: 'p:123', column: 1, message: 'Jam.Short: Too short.' },
    { tool: 'docs audit', level: 'error', file: PAGE, line: null, message: 'dangling link -> x.md' },
  ])
  // One build, with the request applied, in its worktree; Vale on the page
  // applied, in a folder of its book that is gone after; the audit on its
  // path; the request's branch, index and files untouched.
  const builds = calls.filter((c) => c.cmd === '/build')
  assert.equal(builds.length, 1)
  assert.deepEqual(builds[0].args.slice(0, 5), ['build', '--root', wt, '--requests', 'COV-1'])
  assert.equal(builds[0].cwd, wt)
  const vale = calls.find((c) => c.cmd.endsWith('/vale.sh'))
  assert.equal(vale.cmd, join(wt, 'scripts/vale.sh'))
  assert.match(vale.args[0], /^metafore\/books\/architecture\/\.specboard-check-[0-9a-f]+\/manual\.md$/)
  assert.equal(vale.text, '---\nsummary: The manual.\n---\n# Manual\n\n## Steps\n\nFirst two step.\n\n\nA new paragraph.\n\nSee [](gone.md).\n\nLast.\n')
  for (const book of ['architecture', 'help']) assert.ok(!readdirSync(join(wt, 'metafore/books', book)).some((f) => f.startsWith('.specboard-check')), book)
  assert.deepEqual(calls.find((c) => c.cmd === 'python3').args.slice(1), ['metafore/books/architecture', '--exclude', '*.specboard-check-*'])
  assert.deepEqual([git(wt, 'status', '--porcelain'), git(wt, 'rev-parse', 'HEAD')], before)
})

test('Check lists a stale slot of the request as a warning', async (t) => {
  const { root, wt, exec } = await checked(t, { yml: 'checks: {}\n' })
  writeFileSync(join(wt, PAGE), MANUAL.replace('[one]', '[uno]'))
  const findings = await check({ root, id: 'COV-1', exec, build: ['/build', 'build'] })
  const stale = findings.filter((f) => f.tool === 'request check')
  assert.equal(stale.length, 1, JSON.stringify(findings))
  assert.deepEqual({ ...stale[0], message: undefined }, { tool: 'request check', level: 'warning', file: PAGE, line: 8, page: PAGE, place: 'p:49', message: undefined, req: 'COV-1', slot: '1' })
  assert.match(stale[0].message, /^stale: /)
})

test('placer: a line of a page applied goes to its slot\'s line or its page\'s own', async (t) => {
  const { wt } = await checked(t)
  const { overlay, requestYml } = await tooling()
  const o = overlay(wt, ['COV-1'], { places: true })
  const plain = overlay(wt, ['COV-1'])
  const place = placer(o, { source: (f) => readFileSync(join(wt, f), 'utf8'), yml: (req) => requestYml(wt, req) })
  const page = 'architecture/manual.md'
  const slot = { file: YML, page: PAGE, req: 'COV-1', slot: '2', pageLine: 10 }
  // In the applied text, in the marked text as the site renders it, and in the marked text with places.
  for (const text of [o.pages.get(page), plain.marked.get(page), o.marked.get(page)]) {
    const lines = text.split('\n')
    assert.deepEqual(place(page, lines.indexOf('See [](gone.md).') + 1, text), { ...slot, line: 11, slotLine: 3, place: 's:COV-1/2:18' })
    assert.deepEqual(place(page, lines.indexOf('Last.') + 1, text), { file: PAGE, line: 12, page: PAGE, place: 'p:123' })
    assert.deepEqual(place(page, lines.indexOf('## Steps') + 1, text), { file: PAGE, line: 6, page: PAGE, place: 'p:39' })
  }
  // A line with an inline change holds the page's text and the slot's: the
  // part that holds what the message quotes, else the slot's; with a
  // column, the part there.
  const inline = { file: YML, page: PAGE, req: 'COV-1', slot: '1', line: 6, slotLine: 1, pageLine: 8 }
  for (const text of [o.pages.get(page), plain.marked.get(page)]) {
    const n = text.split('\n').findIndex((l) => l.startsWith('First ')) + 1
    assert.deepEqual(place(page, n, text, { message: 'a word: two' }), { ...inline, place: 's:COV-1/1:0' })
    assert.deepEqual(place(page, n, text, { message: 'no quote' }), { ...inline, place: 's:COV-1/1:0' })
    assert.deepEqual(place(page, n, text, { message: 'a word: "step"' }), { file: PAGE, line: 8, page: PAGE, place: 'p:87' })
  }
  assert.deepEqual(place(page, 8, o.pages.get(page), { column: 1 }), { file: PAGE, line: 8, page: PAGE, place: 'p:49' })
  assert.deepEqual(place(page, 8, o.pages.get(page), { column: 8 }), { ...inline, place: 's:COV-1/1:1' })
  // A page no request changes keeps its line.
  assert.deepEqual(place('architecture/INDEX.md', 3), { file: 'metafore/books/architecture/INDEX.md', line: 3, page: 'metafore/books/architecture/INDEX.md', place: 'p:22' })
})

test('placer: a part of a line goes on only where its source does; a message with no \': \' quotes nothing', () => {
  // A deletion joins "ab " and "cd", four lines apart in the page's source,
  // in one line.
  const own = 'ab x\ny\nz\ncd\n'
  const page = 'b/p.md'
  const o = {
    applied: [],
    changes: new Map(),
    marked: new Map([[page, 'ab cd\n']]),
    places: new Map([[page, [{ src: 'p', from: 0, n: 3, len: 3 }, { src: 'p', from: 10, n: 3, len: 3 }]]]),
  }
  const place = placer(o, { source: () => own, yml: () => null })
  const at = { file: 'metafore/books/b/p.md', page: 'metafore/books/b/p.md' }
  assert.deepEqual(place(page, 1, undefined, { message: 'a link: cd' }), { ...at, line: 4, place: 'p:10' })
  assert.deepEqual(place(page, 1, undefined, { message: 'bcd' }), { ...at, line: 1, place: 'p:0' })
})

test('inWorker: a worker that does not start, or runs too long, fails the request tooling\'s promises', async () => {
  const thrown = inWorker(() => { throw new Error('no threads') })({ wt: '/x', id: 'COV-1' })
  await assert.rejects(thrown.overlay, /the check worker did not start: no threads/)
  await assert.rejects(thrown.check, /the check worker did not start: no threads/)
  let terminated = false
  const slow = new EventEmitter()
  slow.terminate = () => { terminated = true; slow.emit('exit', 1) }
  const late = inWorker(() => slow, { timeout: 20 })({ wt: '/x', id: 'COV-1' })
  await assert.rejects(late.overlay, /took longer than/)
  await assert.rejects(late.check, /took longer than/)
  assert.ok(terminated)
})

test('Check returns a finding, not an error, when the worker does not start', async (t) => {
  const { root, exec } = await checked(t, { yml: 'checks: {}\n' })
  const findings = await check({ root, id: 'COV-1', exec, build: ['/build', 'build'], tools: inWorker(() => { throw new Error('no threads') }) })
  assert.ok(findings.some((f) => f.tool === 'request check' && /did not start: no threads/.test(f.message)), JSON.stringify(findings))
})

test('Check skips Vale and the audit when checks names neither; the audit is off by default', async (t) => {
  for (const yml of ['checks: {}\n', 'checks:\n  vale: ""\n']) {
    const { root, exec, calls } = await checked(t, { yml })
    await check({ root, id: 'COV-1', exec, build: ['/build', 'build'] })
    assert.deepEqual(calls.map((c) => c.cmd), ['/build'], yml)
  }
  const { root, exec, calls } = await checked(t, { yml: '' })
  await check({ root, id: 'COV-1', exec, build: ['/build', 'build'] })
  assert.deepEqual(calls.map((c) => c.cmd).sort(), ['/build', join(requests.worktree(root, 'COV-1'), 'scripts/vale.sh')])
})

test('the check route runs Check and keeps its last result', async (t) => {
  const { root, exec } = await checked(t)
  const app = await createApp({ root, log: () => {}, bundle: async () => 'bundle', checkpoints: { sweep: 3_600_000 }, options: { check: { exec, build: ['/build', 'build'] } } })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path) => (await fetch(base + path, { method, headers: { 'content-type': 'application/json' }, body: method === 'POST' ? '{}' : undefined })).json()
  assert.deepEqual(await call('GET', '/api/requests/COV-1/check'), { running: false, at: null, findings: [] })
  const [a, b] = await Promise.all([call('POST', '/api/requests/COV-1/check'), call('POST', '/api/requests/COV-1/check')])
  assert.equal(a.findings.length, 4)
  assert.deepEqual(a, b)
  assert.deepEqual(await call('GET', '/api/requests/COV-1/check'), a)
  assert.equal((await fetch(base + '/api/requests/nope/check')).status, 404)
})

test('Check runs the book build with the request applied: a finding in a slot\'s text at the slot\'s line', { timeout: 120_000 }, async (t) => {
  const { root, wt } = await checked(t, { yml: 'checks: {}\n' })
  const findings = await check({ root, id: 'COV-1' })
  assert.deepEqual(findings.filter((f) => f.tool === 'book build' && f.page === PAGE), [
    { tool: 'book build', level: 'error', file: YML, line: 11, page: PAGE, req: 'COV-1', slot: '2', slotLine: 3, pageLine: 10, place: 's:COV-1/2:25', message: 'link to a page that isn\'t there: gone.md' },
  ])
  assert.ok(!findings.some((f) => f.tool === 'check' || /second level-1/.test(f.message)), JSON.stringify(findings))
  assert.ok(!existsSync(join(wt, '.specboard', 'tmp', 'build')) || !readdirSync(join(wt, '.specboard', 'tmp', 'build')).length)
})
