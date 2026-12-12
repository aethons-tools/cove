import assert from 'node:assert/strict'
import { writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { check, dedupe, parseAudit, parseBuild, parseVale, run } from '../src/check.js'
import { createApp } from '../src/server.js'
import * as requests from '../src/requests.js'
import { fixture, git } from './fixture.js'

const PAGE = 'metafore/books/architecture/manual.md'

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

test('parseBuild: the book build\'s errors and warnings, those on the marks the tool changes\'', () => {
  const out = [
    'not JSON',
    JSON.stringify({ level: 'error', file: 'docs/INDEX.md', line: 7, message: 'link to a page that isn\'t there: gone.md' }),
    JSON.stringify({ level: 'error', file: 'docs/manual.md', line: 9, message: 'changed text with no mark: "One."' }),
    JSON.stringify({ level: 'error', file: 'docs/changes.md', line: 5, message: 'COV-1 has no change site: if it shipped, drop its section' }),
    JSON.stringify({ level: 'info', file: 'docs/x.md', line: 1, message: 'fine' }),
  ].join('\n')
  assert.deepEqual(parseBuild(out), [
    { tool: 'book build', level: 'error', file: 'docs/INDEX.md', line: 7, message: 'link to a page that isn\'t there: gone.md' },
    { tool: 'changes', level: 'error', file: 'docs/manual.md', line: 9, message: 'changed text with no mark: "One."' },
    { tool: 'changes', level: 'error', file: 'docs/changes.md', line: 5, message: 'COV-1 has no change site: if it shipped, drop its section', section: 'COV-1' },
  ])
})

test('dedupe drops what is reported twice and sorts by file and line', () => {
  const a = { tool: 'book build', level: 'error', file: 'b.md', line: 3, message: 'x' }
  const c = { tool: 'vale', level: 'error', file: 'a.md', line: 9, message: 'y' }
  assert.deepEqual(dedupe([{ tool: 'check', file: null, line: null, message: 'z' }, a, { ...a }, c]), [
    c, a, { tool: 'check', file: null, line: null, message: 'z' },
  ])
})

// checked opens COV-1 with a changed page, and fakes the tools: git runs
// for real, and the book build is the command options.check.build names.
async function checked (t, { yml = 'checks:\n  vale: scripts/vale.sh\n  audit: {path: metafore/books/architecture}\n' } = {}) {
  const { root } = fixture(t, { yml })
  await requests.open(root, 'COV-1')
  const wt = requests.worktree(root, 'COV-1')
  writeFileSync(join(wt, PAGE), '---\nsummary: The manual.\n---\n# Manual\n\nNew text.\n')
  const calls = []
  const exec = async (cmd, args, opts) => {
    if (cmd === 'git') return run(cmd, args, opts)
    calls.push({ cmd, args, cwd: opts.cwd })
    if (cmd === '/build') {
      // The snapshot holds the page as it is on disk.
      const ref = args[args.indexOf('--ref') + 1]
      const text = git(root, 'show', `${ref}:${PAGE}`)
      return { code: 1, stdout: JSON.stringify({ level: 'error', file: PAGE, line: 6, message: `link to a page that isn't there: ${text.split('\n')[5]}` }) + '\n', stderr: '' }
    }
    if (cmd.endsWith('/vale.sh')) return { code: 0, stdout: ` ${args.at(-1)}\n 6:1  warning  Avoid using 'will'.  Google.Will\n`, stderr: '' }
    if (cmd === 'python3') return { code: 1, stdout: 'ERROR manual.md: dangling link -> x.md\nWARN  INDEX.md: weak read_when trigger\n', stderr: '' }
    return { code: 127, stdout: '', stderr: `no ${cmd}` }
  }
  return { root, wt, exec, calls }
}

test('check runs each tool in the request\'s worktree and lists their findings at their lines', async (t) => {
  const { root, wt, exec, calls } = await checked(t)
  const before = [git(wt, 'status', '--porcelain'), git(wt, 'rev-parse', 'HEAD')]
  const findings = await check({ root, id: 'COV-1', exec, build: ['/build', 'build'] })
  assert.deepEqual(findings, [
    { tool: 'book build', level: 'error', file: PAGE, line: 6, message: 'link to a page that isn\'t there: New text.' },
    { tool: 'vale', level: 'warning', file: PAGE, line: 6, column: 1, message: 'Google.Will: Avoid using \'will\'.' },
    { tool: 'docs audit', level: 'error', file: PAGE, line: null, message: 'dangling link -> x.md' },
  ])
  // One build, of both books, on the request as it is on disk; Vale on the
  // changed pages and the audit on its path, both in the worktree; the
  // request's own branch, index and files untouched; no branch left.
  const builds = calls.filter((c) => c.cmd === '/build')
  assert.equal(builds.length, 1)
  assert.deepEqual(builds[0].args.slice(builds[0].args.indexOf('--book')), ['--book', 'metafore/books/architecture', '--book', 'metafore/books/help', '--json'])
  assert.ok(!builds[0].args.includes('--against'))
  assert.deepEqual(calls.find((c) => c.cmd.endsWith('/vale.sh')), { cmd: join(wt, 'scripts/vale.sh'), args: [PAGE], cwd: wt })
  assert.deepEqual(calls.find((c) => c.cmd === 'python3').args.slice(1), ['metafore/books/architecture'])
  assert.deepEqual([git(wt, 'status', '--porcelain'), git(wt, 'rev-parse', 'HEAD')], before)
  assert.equal(git(root, 'branch', '--list', 'specboardcheck/*'), '')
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
  assert.equal(a.findings.length, 3)
  assert.deepEqual(a, b)
  assert.deepEqual(await call('GET', '/api/requests/COV-1/check'), a)
  assert.equal((await fetch(base + '/api/requests/nope/check')).status, 404)
})

test('Check runs the book build: its findings at their files and lines', { timeout: 120_000 }, async (t) => {
  const { root, wt } = await checked(t, { yml: 'checks: {}\n' })
  writeFileSync(join(wt, PAGE), '---\nsummary: The manual.\n---\n# Manual\n\nSee [](gone.md).\n')
  const findings = await check({ root, id: 'COV-1' })
  assert.deepEqual(findings.filter((f) => f.file === PAGE), [
    { tool: 'book build', level: 'error', file: PAGE, line: 6, message: 'link to a page that isn\'t there: gone.md' },
  ])
  assert.ok(!findings.some((f) => f.tool === 'check'), JSON.stringify(findings))
  assert.equal(git(root, 'branch', '--list', 'specboardcheck/*'), '')
})
