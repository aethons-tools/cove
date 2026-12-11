import assert from 'node:assert/strict'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import { join } from 'node:path'
import { test } from 'node:test'
import { fileURLToPath } from 'node:url'
import YAML from 'yaml'
import { check, dedupe, locate, parseAntora, parseBuild, parseAudit, parseChanges, parseVale, playbook, resolve, run } from '../src/check.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'
import { MIXED, fixture, git } from './fixture.js'

const require = createRequire(import.meta.url)
const DIAGRAMS_JS = fileURLToPath(new URL('../../../standards/extensions/diagrams.js', import.meta.url))
const REF = 'specboardcheck/ab12/topic'
const SOURCE = { url: 'https://github.com/aethons-tools/cove.git', local: '/cove/.git', worktree: false, reftype: 'branch', startPath: 'docs' }
const log = (e) => JSON.stringify({ time: 1, name: 'asciidoctor', ...e })

// What Antora printed for a broken xref and an unmarked difference
// (--log-format json, asciidoc sourcemap on).
const ANTORA = [
  'Some line that is not JSON',
  log({ level: 'error', file: { path: 'docs/modules/ROOT/pages/manual-specboard.adoc', line: 169 }, source: { ...SOURCE, refname: REF }, msg: 'target of xref not found: nowhere-at-all.adoc' }),
  log({ level: 'error', file: { path: 'docs/modules/ROOT/pages/old.adoc', line: 3 }, source: { ...SOURCE, refname: 'specboardcheck/ab12/goal' }, msg: 'target of xref not found: base.adoc' }),
  log({ level: 'info', msg: 'site generated' }),
  log({ level: 'warn', name: 'books', msg: 'no clone at /x; building without the architecture book' }),
  log({ level: 'fatal', name: 'antora', hint: 'Add the --stacktrace option to see the cause of the error.', msg: 'changes.js:\n  modules/ROOT/pages/manual.adoc: changed text with no mark: "manual/ is the user-facing manual: what each part of the ..."\n  goal: ROOT:gone.adoc is only in next: list it with change::<change>[removed=gone.adoc]\n  modules/ROOT/pages/changes.adoc: older has no change site: if it shipped, drop its section' }),
].join('\n')

test('parseAntora: the topic\'s messages with their file and line, and each error of changes.js', () => {
  const got = parseAntora(ANTORA, { ref: REF })
  assert.deepEqual(got, [
    { tool: 'antora', level: 'error', file: 'docs/modules/ROOT/pages/manual-specboard.adoc', line: 169, message: 'target of xref not found: nowhere-at-all.adoc' },
    { tool: 'antora', level: 'warning', file: null, line: null, message: 'no clone at /x; building without the architecture book' },
    { tool: 'changes.js', level: 'error', file: null, line: null, page: 'modules/ROOT/pages/manual.adoc', message: 'changed text with no mark: "manual/ is the user-facing manual: what each part of the ..."', snippet: 'manual/ is the user-facing manual: what each part of the ...' },
    { tool: 'changes.js', level: 'error', file: null, line: null, message: 'goal: ROOT:gone.adoc is only in next: list it with change::<change>[removed=gone.adoc]' },
    { tool: 'changes.js', level: 'error', file: null, line: null, page: 'modules/ROOT/pages/changes.adoc', message: 'older has no change site: if it shipped, drop its section', section: 'older' },
  ])
  // A fatal error that is not changes.js's is a finding too.
  assert.deepEqual(parseAntora(log({ level: 'fatal', msg: 'ui.bundle.url: must be of type String' })), [
    { tool: 'antora', level: 'error', file: null, line: null, message: 'ui.bundle.url: must be of type String' },
  ])
})

test('parseChanges: a mark naming no section', () => {
  assert.deepEqual(parseChanges('modules/ROOT/pages/a.adoc: the mark cov-9 names no section of changes.adoc'), {
    tool: 'changes.js', level: 'error', file: null, line: null, page: 'modules/ROOT/pages/a.adoc', message: 'the mark cov-9 names no section of changes.adoc', mark: 'cov-9',
  })
})

test('locate finds the text changes.js quotes, through the markup', () => {
  const src = [
    '= The Jam manual (`manual/`)',
    ':summary: x',
    '',
    '`manual/` is the *user-facing* manual: what each part of the Jam app does,',
    'for the person using it.',
  ].join('\n')
  assert.equal(locate(src, 'manual/ is the user-facing manual: what each part of the ...'), 4)
  // Across lines, and with an entity Asciidoctor wrote.
  assert.equal(locate(src, 'app does, for the person&#8217;s'), 4)
  assert.equal(locate(src, 'nothing like this at all'), null)
})

test('resolve places a changes.js finding in the book whose page holds it', async () => {
  const pages = {
    'manual/modules/ROOT/pages/manual.adoc': '= Other\n\nUnrelated text here.\n',
    'docs/modules/ROOT/pages/manual.adoc': '= Manual\n\nSome text.\n\n`manual/` is the *user-facing* manual: what each part does.\n',
    'docs/modules/ROOT/pages/changes.adoc': '= Changes\n\n[#older]\n== Older\n',
    'docs/modules/ROOT/pages/a.adoc': '= A\n\n[change=cov-9]\nText.\n',
  }
  const read = async (f) => pages[f] ?? null
  const got = parseAntora(ANTORA, { ref: REF }).filter((f) => f.tool === 'changes.js')
  assert.deepEqual(await resolve(got[0], { read }), { tool: 'changes.js', level: 'error', file: 'docs/modules/ROOT/pages/manual.adoc', line: 5, message: 'changed text with no mark: "manual/ is the user-facing manual: what each part of the ..."' })
  assert.deepEqual(await resolve(got[1], { read }), got[1])
  assert.equal((await resolve(got[2], { read })).line, 3)
  assert.deepEqual(await resolve(parseChanges('modules/ROOT/pages/a.adoc: the mark cov-9 names no section of changes.adoc'), { read }),
    { tool: 'changes.js', level: 'error', file: 'docs/modules/ROOT/pages/a.adoc', line: 3, message: 'the mark cov-9 names no section of changes.adoc' })
  // Not found in either book: the one the topic changed, with no line.
  const lost = parseChanges('modules/ROOT/pages/manual.adoc: changed text with no mark: "gone gone gone"')
  assert.deepEqual(await resolve(lost, { read, changed: ['manual/modules/ROOT/pages/manual.adoc'] }),
    { tool: 'changes.js', level: 'error', file: 'manual/modules/ROOT/pages/manual.adoc', line: null, message: 'changed text with no mark: "gone gone gone"' })
})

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

test('dedupe drops what both builds report and sorts by file and line', () => {
  const a = { tool: 'antora', level: 'error', file: 'b.adoc', line: 3, message: 'x' }
  const c = { tool: 'changes.js', level: 'error', file: 'a.adoc', line: 9, message: 'y', against: 'goal' }
  assert.deepEqual(dedupe([{ tool: 'check', file: null, line: null, message: 'z' }, a, { ...a }, c, { ...c, against: 'main' }]), [
    { ...c, against: 'goal and main' }, a, { tool: 'check', file: null, line: null, message: 'z' },
  ])
})

const PLAYBOOK = `site:
  title: Jam books
  start_page: released@jam:ROOT:index.adoc
content:
  sources:
  - url: ..
    start_path: manual
    branches: [release, main, goal]
antora:
  extensions:
  - require: ./extensions/books.js
    books:
    - name: architecture
      dir: ..
      start_path: docs
      branches: [release, main, goal]
  - require: '@antora/lunr-extension'
  - require: ../standards/extensions/diagrams.js
  - require: ../standards/extensions/changes.js
    versions: {goal: next}
    unmarked: show
asciidoc:
  extensions:
  - ../standards/extensions/internal-blocks.js
ui:
  bundle:
    url: ./build/ui-spring.zip
  supplemental_files: ../standards/ui/supplemental
output:
  dir: ./build/site
`

test('playbook builds the topic as Goal against a base, failing on an unmarked difference', () => {
  const pb = YAML.parse(playbook(PLAYBOOK, { wt: '/r/.specboard/worktrees/x', root: '/r', topic: 't/topic', base: 't/goal', out: '/r/out' }))
  const branches = ['t/goal', 't/topic']
  const version = { 't/goal': 'next', 't/topic': 'goal' }
  assert.equal(pb.site.start_page, 'goal@jam:ROOT:index.adoc')
  assert.deepEqual(pb.content.sources, [{ url: '/r', start_path: 'manual', branches, version }])
  assert.deepEqual(pb.antora.extensions, [
    { require: '/r/.specboard/worktrees/x/manual/extensions/books.js', books: [{ name: 'architecture', dir: '/r', start_path: 'docs', branches, version }] },
    // cove's diagrams.js, not the worktree's, which may predate missing_browser.
    { require: DIAGRAMS_JS, missing_browser: 'note', cache_dir: '/r/manual/build/diagrams' },
    { require: '/r/.specboard/worktrees/x/standards/extensions/changes.js', versions: { goal: 'next' }, unmarked: 'error' },
  ])
  assert.deepEqual(pb.asciidoc, { extensions: ['/r/.specboard/worktrees/x/standards/extensions/internal-blocks.js'], sourcemap: true })
  assert.deepEqual(pb.ui, { bundle: { url: '/r/manual/build/ui-spring.zip' }, supplemental_files: '/r/.specboard/worktrees/x/standards/ui/supplemental' })
  assert.deepEqual(pb.output, { dir: '/r/out' })
  // A playbook that names no changes.js gets cove's.
  const added = YAML.parse(playbook(PLAYBOOK.replace(/changes\.js/, 'other.js'), { wt: '/w', root: '/r', topic: 'a', base: 'b', out: '/o' }))
  assert.deepEqual(added.antora.extensions.at(-1), { require: fileURLToPath(new URL('../../../standards/extensions/changes.js', import.meta.url)), versions: { goal: 'next' }, unmarked: 'error' })
})

// A topic with a changed page, and the tools faked: git runs for real.
async function checked (t) {
  const { root } = fixture(t)
  await topics.open(root, { topic: 'x', title: 'X' }, { log: () => {} })
  const wt = topics.worktree(root, 'x')
  writeFileSync(join(wt, 'manual/antora-playbook.yml'), PLAYBOOK)
  writeFileSync(join(wt, 'docs/modules/ROOT/pages/manual.adoc'), '= Manual\n\nNew text, not marked.\n')
  mkdirSync(join(root, 'manual/node_modules/.bin'), { recursive: true })
  writeFileSync(join(root, 'manual/node_modules/.bin/antora'), '')
  const calls = []
  const exec = async (cmd, args, opts) => {
    if (cmd === 'git') return run(cmd, args, opts)
    calls.push({ cmd, args, cwd: opts.cwd })
    if (cmd.endsWith('/antora')) {
      const pb = YAML.parse(readFileSync(args.at(-1), 'utf8'))
      const topic = pb.content.sources[0].version
      const ref = Object.keys(topic).find((b) => topic[b] === 'goal')
      // The snapshot holds the page as it is on disk.
      const text = git(root, 'show', `${ref}:docs/modules/ROOT/pages/manual.adoc`)
      return {
        code: 1,
        stdout: [
          log({ level: 'error', file: { path: 'docs/modules/ROOT/pages/manual.adoc', line: 3 }, source: { ...SOURCE, refname: ref }, msg: 'target of xref not found: x.adoc' }),
          log({ level: 'fatal', msg: `changes.js:\n  modules/ROOT/pages/manual.adoc: changed text with no mark: "${text.split('\n')[2]}"\n  modules/ROOT/pages/changes.adoc: older has no change site: if it shipped, drop its section` }),
        ].join('\n'),
        stderr: '',
      }
    }
    if (cmd.endsWith('/vale.sh')) return { code: 0, stdout: ` ${args.at(-1)}\n 3:1  warning  Avoid using 'will'.  Google.Will\n`, stderr: '' }
    if (cmd === 'python3') return { code: 1, stdout: 'ERROR modules/ROOT/pages/manual.adoc: dangling link -> x.adoc\nWARN  modules/ROOT/pages/INDEX.adoc: weak read_when trigger\n', stderr: '' }
    return { code: 127, stdout: '', stderr: `no ${cmd}` }
  }
  return { root, wt, exec, calls }
}

test('check runs each tool in the worktree and lists their findings at their lines', async (t) => {
  const { root, wt, exec, calls } = await checked(t)
  const before = [git(wt, 'status', '--porcelain'), git(wt, 'rev-parse', 'HEAD')]
  const findings = await check({ root, topic: 'x', exec })
  const page = 'docs/modules/ROOT/pages/manual.adoc'
  assert.deepEqual(findings, [
    { tool: 'changes.js', level: 'error', file: 'docs/modules/ROOT/pages/changes.adoc', line: 3, message: 'older has no change site: if it shipped, drop its section', against: 'main' },
    { tool: 'antora', level: 'error', file: page, line: 3, message: 'target of xref not found: x.adoc' },
    { tool: 'changes.js', level: 'error', file: page, line: 3, message: 'changed text with no mark: "New text, not marked."', against: 'goal and main' },
    { tool: 'vale', level: 'warning', file: page, line: 3, column: 1, message: 'Google.Will: Avoid using \'will\'.' },
    { tool: 'docs audit', level: 'error', file: page, line: null, message: 'dangling link -> x.adoc' },
  ])
  // Vale on the changed pages, the audit on docs/, both in the worktree;
  // the topic's own branch, index and files untouched; no branch left.
  assert.deepEqual(calls.find((c) => c.cmd.endsWith('/vale.sh')), { cmd: join(wt, 'scripts/vale.sh'), args: ['docs/modules/ROOT/pages/changes.adoc', page], cwd: wt })
  assert.equal(calls.filter((c) => c.cmd.endsWith('/antora')).length, 2)
  assert.deepEqual(calls.find((c) => c.cmd === 'python3').args.slice(1, 2), ['docs'])
  assert.deepEqual([git(wt, 'status', '--porcelain'), git(wt, 'rev-parse', 'HEAD')], before)
  assert.equal(git(root, 'branch', '--list', 'specboardcheck/*'), '')
})

test('the check route runs Check and keeps its last result', async (t) => {
  const { root, exec } = await checked(t)
  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => 'bundle', options: { check: { exec } } })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path) => (await fetch(base + path, { method, headers: { 'content-type': 'application/json' }, body: method === 'POST' ? '{}' : undefined })).json()
  assert.deepEqual(await call('GET', '/api/topics/x/check'), { running: false, at: null, findings: [] })
  const [a, b] = await Promise.all([call('POST', '/api/topics/x/check'), call('POST', '/api/topics/x/check')])
  assert.equal(a.findings.length, 5)
  assert.deepEqual(a, b)
  assert.deepEqual(await call('GET', '/api/topics/x/check'), a)
  assert.equal((await fetch(base + '/api/topics/nope/check')).status, 404)
})

test('the books\' build runs options.check.antora when set (bin/specboard build)', async (t) => {
  const { root, exec, calls } = await checked(t)
  const sea = join(root, 'specboard')
  writeFileSync(sea, '')
  const findings = await check({ root, topic: 'x', exec: (cmd, args, opts) => exec(cmd === sea ? '/antora' : cmd, args, opts), antora: [sea, 'build'] })
  assert.ok(findings.some((f) => f.tool === 'antora' && f.message === 'target of xref not found: x.adoc'), JSON.stringify(findings))
  const builds = calls.filter((c) => c.cmd === '/antora')
  assert.equal(builds.length, 2)
  for (const b of builds) assert.deepEqual(b.args.slice(0, 5), ['build', '--log-format', 'json', '--log-level', 'warn'])
})

// renderDiagrams does what Antora does with the playbook's diagrams.js (at
// file, a playbook Check wrote) on a page with a Mermaid block, in a studio
// with no headless Chrome: the page's HTML and the build's JSON log.
function renderDiagrams (file, page) {
  const e = YAML.parse(readFileSync(file, 'utf8')).antora.extensions.find((x) => x.require.endsWith('/diagrams.js'))
  const config = Object.fromEntries(Object.entries(e).map(([k, v]) => [k.replace(/_(.)/g, (_, c) => c.toUpperCase()), v]))
  const logged = []
  const on = {}
  const getLogger = (name) => ({ warn: (msg) => logged.push(log({ level: 'warn', name, msg })) })
  require(e.require).register.call({ once: (event, fn) => { on[event] = fn }, getLogger }, {
    config: { ...config, kitBrowser: join(file, '..', 'no-chrome') },
    playbook: { dir: join(file, '..'), env: {} },
  })
  const siteAsciiDocConfig = {}
  on.beforeProcess({ siteAsciiDocConfig })
  const asciidoctor = require('@asciidoctor/core')()
  const registry = asciidoctor.Extensions.create()
  siteAsciiDocConfig.extensions[0].register(registry, { file: { src: { component: 'jam', version: 'goal', module: 'ROOT', relative: 'index.adoc' } }, contentCatalog: null })
  const html = asciidoctor.convert(page, { extension_registry: registry })
  return { html, stdout: logged.join('\n') }
}

test('with no headless Chrome, diagrams show their source and Check has one finding, though standards/ predates missing_browser', async (t) => {
  const { root, wt } = await checked(t)
  // The repository's own diagrams.js, from before the option, fails without Chrome.
  mkdirSync(join(wt, 'standards/extensions'), { recursive: true })
  writeFileSync(join(wt, 'standards/extensions/diagrams.js'), "module.exports = { register () { throw new Error('no headless Chrome to render diagrams') } }\n")
  const pages = []
  const exec = async (cmd, args, opts) => {
    if (cmd === 'git') return run(cmd, args, opts)
    if (cmd.endsWith('/antora')) {
      const { html, stdout } = renderDiagrams(args.at(-1), '= About\n\n[mermaid,alt="A flow"]\n----\ngraph LR\n----\n\n[mermaid,alt="Another"]\n----\ngraph TD\n----\n')
      pages.push(html)
      return { code: 0, stdout, stderr: '' }
    }
    return { code: 0, stdout: '', stderr: '' }
  }
  const findings = await check({ root, topic: 'x', exec })
  assert.equal(pages.length, 2)
  for (const html of pages) assert.equal(html.match(/Diagram not drawn: no headless Chrome/g)?.length, 2, html)
  assert.deepEqual(findings, [{ tool: 'antora', level: 'warning', file: null, line: null, message: 'no headless Chrome: diagrams not drawn or checked' }])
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

// A topic on a repository whose one book is a Markdown book, on goal and
// on main, with no playbook.
const MD_FILES = Object.fromEntries(Object.entries(MIXED).filter(([f]) => f.startsWith('docs/')))
async function markdownTopic (t) {
  const { root, seed, origin } = fixture(t, { files: MD_FILES, yml: 'books: [docs]\nplaybook:\nchecks:\n  vale: scripts/vale.sh\n' })
  // main has the book too, and an older change's section that shipped.
  git(seed, 'checkout', '--quiet', 'main')
  git(seed, 'merge', '--quiet', 'goal')
  git(seed, 'push', '--quiet', origin, 'main')
  git(seed, 'checkout', '--quiet', 'goal')
  await topics.open(root, { topic: 'x', title: 'X', change: 'COV-9' }, { log: () => {} })
  return { root, wt: topics.worktree(root, 'x') }
}

test('Check on a Markdown book: the book build twice, its findings at their lines, and no Antora', async (t) => {
  const { root, wt } = await markdownTopic(t)
  const page = 'docs/manual.md'
  writeFileSync(join(wt, page), '---\nsummary: The manual.\n---\n# Manual\n\n## Steps\n\nOne.\n\nNew text, not marked.\n')
  writeFileSync(join(wt, 'docs/usage/serve.md'), '---\n---\n# Serve `jam`\n\n:::change{id=COV-9}\n\nMarked.\n\n```sh\njam serve\n\n:::\n')
  const calls = []
  const exec = async (cmd, args, opts) => {
    if (cmd !== 'git') calls.push({ cmd, args })
    if (cmd.endsWith('/vale.sh')) return { code: 0, stdout: ` ${page}\n 9:1  warning  Avoid using 'will'.  Google.Will\n`, stderr: '' }
    return run(cmd, args, opts)
  }
  const findings = await check({ root, topic: 'x', exec })
  const builds = calls.filter((c) => c.args.includes('build'))
  assert.equal(builds.length, 2)
  assert.ok(!calls.some((c) => c.cmd.endsWith('/antora')))
  assert.deepEqual(findings, [
    { tool: 'book build', level: 'error', file: 'docs/INDEX.md', line: 6, message: 'link to a page that isn\'t there: gone.md' },
    { tool: 'book build', level: 'error', file: 'docs/INDEX.md', line: 6, message: 'link to a section that isn\'t there: manual.md#nowhere' },
    { tool: 'vale', level: 'warning', file: page, line: 9, column: 1, message: 'Google.Will: Avoid using \'will\'.' },
    { tool: 'changes', level: 'error', file: page, line: 10, message: 'changed text with no mark: "New text, not marked."', against: 'goal and main' },
    { tool: 'book build', level: 'warning', file: 'docs/orphan.md', line: 1, message: 'no nav.md lists this page' },
    { tool: 'book build', level: 'error', file: 'docs/orphan.md', line: 1, message: 'the page has no level-1 heading for its title' },
    { tool: 'changes', level: 'warning', file: 'docs/usage/serve.md', line: 9, message: 'the code block here is open to the end of the page, so the board does not mark the page\'s changes until it is closed' },
  ])
  assert.deepEqual(calls.find((c) => c.cmd.endsWith('/vale.sh')).args, ['docs/changes.md', page, 'docs/usage/serve.md'])
  assert.equal(git(root, 'branch', '--list', 'specboardcheck/*'), '')
})

test('Check with AsciiDoc books and no playbook says so, and still builds the Markdown book', async (t) => {
  const { root } = fixture(t, { files: MIXED, yml: 'playbook:\nchecks:\n' })
  await topics.open(root, { topic: 'x', title: 'X', change: 'COV-9' }, { log: () => {} })
  const calls = []
  const exec = async (cmd, args, opts) => {
    if (cmd !== 'git') calls.push({ cmd, args })
    return cmd === 'git' ? run(cmd, args, opts) : { code: 0, stdout: '', stderr: '' }
  }
  const findings = await check({ root, topic: 'x', exec })
  assert.ok(findings.some((f) => f.tool === 'antora' && f.message === 'manual: AsciiDoc books, and specboard.yml names no playbook to build them with'), JSON.stringify(findings))
  assert.ok(!findings.some((f) => /path argument/.test(f.message)), JSON.stringify(findings))
  assert.deepEqual(calls.map((c) => c.args.slice(c.args.indexOf('--book'))), [['--book', 'docs', '--json'], ['--book', 'docs', '--json']])
})
