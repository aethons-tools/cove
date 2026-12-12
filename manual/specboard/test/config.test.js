import assert from 'node:assert/strict'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import YAML from 'yaml'
import * as books from '../src/books.js'
import { Catalog } from '../src/catalog.js'
import { auditArgs, check, command, playbook, run } from '../src/check.js'
import * as checkpoints from '../src/checkpoints.js'
import * as comments from '../src/comments.js'
import { DEFAULTS, atGoal, load, parseConfig, pagePattern } from '../src/config.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'
import { FILES, MIXED, fixture, git } from './fixture.js'

const quiet = { log: () => {} }

test('with no specboard.yml, or an empty one, the config is cove\'s layout', async (t) => {
  const cove = {
    books: ['manual', 'docs'],
    playbook: 'manual/antora-playbook.yml',
    goal: 'goal',
    main: 'main',
    release: 'release',
    topic_branch: 'manual/goal-{topic}',
    checks: {
      vale: 'scripts/vale.sh',
      audit: { path: 'docs', exclude: ['superpowers/*', 'modules/ROOT/pages/changes.adoc'], repo_url: 'https://github.com/aethons-tools/cove/blob/main' },
    },
  }
  assert.deepEqual(parseConfig(null), cove)
  assert.deepEqual(parseConfig(''), cove)
  assert.deepEqual(parseConfig('# nothing\n'), cove)
  assert.deepEqual(DEFAULTS, cove)
  const { root } = fixture(t)
  assert.deepEqual(await load(root), cove)
  // The defaults give the flags AGENTS.md gives the audit.
  assert.deepEqual(auditArgs(cove.checks.audit), ['docs', '--exclude', 'superpowers/*', '--exclude', 'modules/ROOT/pages/changes.adoc', '--repo-url', 'https://github.com/aethons-tools/cove/blob/main'])
})

test('specboard.yml sets each key; a key it omits keeps its default', () => {
  assert.deepEqual(parseConfig('books: [site/guide/, handbook]\n').books, ['site/guide', 'handbook'])
  // A book beside another whose name starts the same is not in it.
  assert.deepEqual(parseConfig('books: [site, sitemap]\n').books, ['site', 'sitemap'])
  assert.equal(parseConfig('playbook: site/playbook.yml\n').playbook, 'site/playbook.yml')
  assert.equal(parseConfig('goal: proposals\n').goal, 'proposals')
  assert.equal(parseConfig('main: trunk\n').main, 'trunk')
  assert.equal(parseConfig('release: shipped\n').release, 'shipped')
  // playbook is for AsciiDoc books only: empty, there is none.
  assert.equal(parseConfig('playbook:\n').playbook, null)
  assert.equal(parseConfig('topic_branch: spec/{topic}\n').topic_branch, 'spec/{topic}')
  const one = parseConfig('main: trunk\n')
  assert.deepEqual({ ...one, main: 'main' }, DEFAULTS)
  // checks names what Check runs: one it omits is skipped.
  assert.deepEqual(parseConfig('checks:\n  vale: bin/lint --strict\n').checks, { vale: 'bin/lint --strict', audit: null })
  assert.deepEqual(parseConfig('checks:\n  audit:\n    path: site/\n').checks, { vale: null, audit: { path: 'site', exclude: [], repo_url: null } })
  assert.deepEqual(parseConfig('checks:\n  audit: {path: docs, exclude: [a/*], repo_url: https://x.test/blob/main}\n').checks.audit,
    { path: 'docs', exclude: ['a/*'], repo_url: 'https://x.test/blob/main' })
  assert.deepEqual(parseConfig('checks: {}\n').checks, { vale: null, audit: null })
  assert.deepEqual(parseConfig('checks:\n').checks, { vale: null, audit: null })
})

test('specboard.yml refuses unknown keys and values of the wrong kind', () => {
  for (const [text, err] of [
    ['- a\n', /not a mapping/],
    ['book: [a]\n', /unknown key book/],
    ['books: []\n', /books: a list/],
    ['books: [../up]\n', /books: a list/],
    ['books: [/abs]\n', /books: a list/],
    ['books: [site, site/guide]\n', /books: site\/guide is in site; a book can't be in another/],
    ['books: [site/guide/a, site/]\n', /books: site\/guide\/a is in site/],
    ['books: [docs, docs/]\n', /books: a book is listed twice/],
    ['playbook: 3\n', /playbook: a path/],
    ['goal: [x]\n', /goal: a branch/],
    ['main: -x\n', /main: a branch/],
    ['release: a..b\n', /release: a branch/],
    ['playbook: [a]\n', /playbook: a path/],
    ['topic_branch: spec/board\n', /\{topic\}/],
    ['checks: [vale]\n', /checks: a mapping/],
    ['checks: {lint: x}\n', /unknown key lint/],
    ['checks: {vale: 3}\n', /checks\.vale: a command/],
    ['checks: {audit: {exclude: [a]}}\n', /checks\.audit\.path/],
    ['checks: {audit: {path: d, exclude: a}}\n', /checks\.audit\.exclude/],
    ['checks: {audit: {path: d, skip: a}}\n', /unknown key skip/],
  ]) {
    assert.throws(() => parseConfig(text), err, text)
  }
  assert.throws(() => parseConfig('nope: 1\n', 'specboard.yml on goal'), /^Error: specboard\.yml on goal: unknown key nope/)
  assert.throws(() => parseConfig('books: [a\n', 'specboard.yml on goal'), /^Error: specboard\.yml on goal: not YAML: /)
})

// MARKDOWN is cove's layout once its books are Markdown books.
const MARKDOWN = {
  'manual/book/book.yml': 'name: jam\ntitle: Jam manual\n',
  'manual/book/nav.md': '* [](index.md)\n',
  'manual/book/index.md': '---\n---\n# About\n',
  'docs/book.yml': 'name: architecture\ntitle: Architecture\n',
  'docs/nav.md': '* [](INDEX.md)\n',
  'docs/INDEX.md': '---\n---\n# Index\n',
}

test('with no specboard.yml, the defaults follow the books in the tree: Markdown books in manual/book and docs, no playbook', async (t) => {
  const markdown = {
    ...DEFAULTS,
    books: ['manual/book', 'docs'],
    playbook: null,
    checks: { ...DEFAULTS.checks, audit: { ...DEFAULTS.checks.audit, exclude: ['superpowers/*', 'nav.md', 'changes.md'] } },
  }
  const { root, seed } = fixture(t, { files: MARKDOWN })
  // The root's checkout is main, which has no books yet: cove's AsciiDoc layout.
  assert.deepEqual(await load(root), DEFAULTS)
  git(root, 'checkout', '--quiet', 'goal')
  assert.deepEqual(await load(root), markdown)
  assert.deepEqual(await atGoal(root, 'goal'), markdown)
  // A file's values still go over them; the audit's excludes are defaults only.
  writeFileSync(join(root, 'specboard.yml'), 'main: trunk\nchecks:\n  audit:\n    path: docs\n')
  assert.deepEqual(await load(root), { ...markdown, main: 'trunk', checks: { vale: null, audit: { path: 'docs', exclude: [], repo_url: null } } })
  // Only docs a Markdown book: the manual's defaults stay AsciiDoc's, the audit's are Markdown's.
  git(seed, 'rm', '--quiet', '-r', 'manual/book')
  git(seed, 'commit', '--quiet', '-m', 'only docs')
  git(seed, 'push', '--quiet', 'origin', 'goal')
  git(root, 'fetch', '--quiet', 'origin')
  assert.deepEqual(await atGoal(root, 'goal'), { ...DEFAULTS, checks: markdown.checks })
  // The mixed tree of the books tests: an AsciiDoc manual and a Markdown docs.
  const mixed = fixture(t, { files: MIXED })
  assert.deepEqual(await atGoal(mixed.root, 'goal'), { ...DEFAULTS, checks: markdown.checks })
})

test('pagePattern and command follow the config', () => {
  const cfg = parseConfig('books: [site/guide]\n')
  assert.ok(pagePattern(cfg).test('site/guide/modules/ROOT/pages/a/b.adoc'))
  assert.ok(!pagePattern(cfg).test('docs/modules/ROOT/pages/a.adoc'))
  assert.ok(!pagePattern(cfg).test('site/guide/modules/ROOT/nav.adoc'))
  assert.ok(pagePattern(cfg, 'module').test('site/guide/modules/ROOT/nav.adoc'))
  assert.ok(pagePattern(cfg, 'changes').test('site/guide/modules/ROOT/pages/changes.adoc'))
  assert.ok(!pagePattern(cfg, 'changes').test('site/guide/modules/other/pages/changes.adoc'))
  assert.deepEqual(command('/wt', 'scripts/vale.sh'), ['/wt/scripts/vale.sh', []])
  assert.deepEqual(command('/wt', 'vale --output line'), ['vale', ['--output', 'line']])
  assert.deepEqual(command('/wt', '/usr/bin/vale'), ['/usr/bin/vale', []])
})

// A repository laid out its own way: one book in site/guide, its playbook
// beside it, goal and main named proposals and trunk, topics on spec/<topic>,
// and its own checks. It has cove's books too, which the whiteboard ignores.
const YML = `books: [site/guide]
playbook: site/playbook.yml
goal: proposals
main: trunk
topic_branch: spec/{topic}
checks:
  vale: bin/lint --strict
  audit:
    path: site/guide
    exclude: [modules/ROOT/pages/changes.adoc]
    repo_url: https://example.test/guide/blob/trunk
`
const GUIDE = {
  'site/playbook.yml': "site:\n  start_page: guide::index.adoc\ncontent:\n  sources:\n  - url: ..\n    start_path: site/guide\nasciidoc:\n  attributes:\n    house: 'Guide'\n",
  'site/guide/antora.yml': 'name: guide\ntitle: The guide\nnav:\n- modules/ROOT/nav.adoc\n',
  'site/guide/modules/ROOT/nav.adoc': '* xref:index.adoc[Start]\n** xref:changes.adoc[]\n',
  'site/guide/modules/ROOT/pages/index.adoc': '= Start\n\nSee xref:changes.adoc[].\n',
  'site/guide/modules/ROOT/pages/changes.adoc': '= Changes\n',
}

function laidOut (t) {
  return fixture(t, { goal: 'proposals', main: 'trunk', files: { ...FILES, ...GUIDE, 'specboard.yml': YML }, yml: YML })
}

test('a topic opens on topic_branch from goal, adds its section to each book in books, and keeps the config', async (t) => {
  const { root } = laidOut(t)
  const out = await topics.open(root, { topic: 'board', title: 'Board' }, quiet)
  assert.equal(out.branch, 'spec/board')
  assert.deepEqual(out.config, parseConfig(YML))
  const wt = topics.worktree(root, 'board')
  assert.equal(git(wt, 'branch', '--show-current'), 'spec/board')
  assert.equal(git(wt, 'rev-parse', 'HEAD'), git(root, 'rev-parse', 'origin/proposals'))
  assert.equal(readFileSync(join(wt, 'site/guide/modules/ROOT/pages/changes.adoc'), 'utf8'), '= Changes\n\n[#board]\n== Board\n\n')
  // cove's books are not this repository's.
  assert.equal(readFileSync(join(wt, 'docs/modules/ROOT/pages/changes.adoc'), 'utf8'), FILES['docs/modules/ROOT/pages/changes.adoc'])
  assert.deepEqual(await topics.configOf(root, 'board'), parseConfig(YML))
})

test('a topic reads specboard.yml from goal when it opens: its own change applies to later topics', async (t) => {
  const { root, seed } = fixture(t)
  await topics.open(root, { topic: 'first', title: 'First' }, quiet)
  // The topic changes specboard.yml; it keeps the config it opened with.
  const wt = topics.worktree(root, 'first')
  writeFileSync(join(wt, 'specboard.yml'), 'topic_branch: other/{topic}\n')
  assert.deepEqual(await topics.configOf(root, 'first'), DEFAULTS)
  // Once the change is on goal, a later topic reads it.
  writeFileSync(join(seed, 'specboard.yml'), 'topic_branch: other/{topic}\nbooks: [docs]\n')
  git(seed, 'add', '-A')
  git(seed, 'commit', '--quiet', '-m', 'specboard.yml')
  git(seed, 'push', '--quiet', 'origin', 'goal')
  const later = await topics.open(root, { topic: 'later', title: 'Later' }, quiet)
  assert.equal(later.branch, 'other/later')
  assert.deepEqual(later.config.books, ['docs'])
  assert.equal((await topics.read(root, 'first')).branch, 'manual/goal-first')
  // Reopening a recorded topic keeps its branch.
  git(root, 'worktree', 'remove', '--force', wt)
  const again = await topics.open(root, { topic: 'first', title: 'First' }, quiet)
  assert.equal(again.branch, 'manual/goal-first')
  // A bad specboard.yml on goal stops the open, and says where it is.
  writeFileSync(join(seed, 'specboard.yml'), 'bookz: [docs]\n')
  git(seed, 'commit', '--quiet', '-am', 'typo')
  git(seed, 'push', '--quiet', 'origin', 'goal')
  await assert.rejects(topics.open(root, { topic: 'bad', title: 'Bad' }, quiet), /specboard\.yml on goal: unknown key bookz/)
})

test('the books, the pages and the catalog are the config\'s', async (t) => {
  const { root } = laidOut(t)
  await topics.open(root, { topic: 'board', title: 'Board' }, quiet)
  const wt = topics.worktree(root, 'board')
  const cfg = await topics.configOf(root, 'board')
  const tree = await books.tree(wt, cfg.books)
  assert.deepEqual(tree.map((b) => [b.book, b.title, b.items.map((it) => it.file)]),
    [['site/guide', 'The guide', ['site/guide/modules/ROOT/pages/index.adoc', 'site/guide/modules/ROOT/pages/changes.adoc']]])
  assert.equal(books.pageFile(wt, 'site/guide/modules/ROOT/pages/index.adoc', cfg.books), join(wt, 'site/guide/modules/ROOT/pages/index.adoc'))
  assert.throws(() => books.pageFile(wt, 'docs/modules/ROOT/pages/INDEX.adoc', cfg.books), /not a book file/)
  assert.throws(() => books.pageFile(wt, 'site/modules/ROOT/pages/x.adoc', cfg.books), /not a book file/)
  await assert.rejects(books.newPage(wt, { book: 'docs', module: 'ROOT', path: 'n.adoc', title: 'N' }, { books: cfg.books }), /no book docs/)
  const made = await books.newPage(wt, { book: 'site/guide', module: 'ROOT', path: 'new.adoc', title: 'New' }, { books: cfg.books })
  assert.deepEqual(made, { file: 'site/guide/modules/ROOT/pages/new.adoc', touched: ['site/guide/modules/ROOT/pages/new.adoc', 'site/guide/modules/ROOT/nav.adoc'] })
  // A path that names the page by a detour is the page.
  assert.deepEqual(await books.removePage(wt, `x/../${made.file}`, cfg.books), [made.file, 'site/guide/modules/ROOT/nav.adoc'])

  const catalog = await new Catalog(wt, cfg).load()
  t.after(() => catalog.close())
  assert.deepEqual(Object.keys(catalog.books), ['site/guide'])
  const page = catalog.page('site/guide/modules/ROOT/pages/index.adoc')
  assert.equal(page.src.version, 'proposals')
  assert.equal(catalog.catalog.getComponentVersion('guide', 'proposals').asciidoc.attributes.house, 'Guide')
  assert.equal(catalog.page('docs/modules/ROOT/pages/INDEX.adoc'), null)
})

test('the server serves the config\'s books, and the marks compare with its goal', async (t) => {
  const { root } = laidOut(t)
  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => 'bundle' })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body) => {
    const res = await fetch(base + path, { method, headers: { 'content-type': 'application/json' }, body: body && JSON.stringify(body) })
    return { status: res.status, body: await res.json().catch(() => null) }
  }
  assert.equal(app.config.goal, 'proposals')
  assert.equal((await call('POST', '/api/topics', { topic: 'board', title: 'Board' })).body.branch, 'spec/board')
  assert.deepEqual((await call('GET', '/api/topics/board/tree')).body.books.map((b) => b.book), ['site/guide'])
  assert.equal((await call('POST', '/api/topics/board/pages', { book: 'manual', module: 'ROOT', path: 'n.adoc', title: 'N' })).status, 400)
  assert.equal((await call('POST', '/api/topics/board/pages', { book: 'site/guide', module: 'ROOT', path: 'n.adoc', title: 'N' })).status, 200)
  // A dropped image saves under its page's book's module.
  const put = async (page) => {
    const res = await fetch(`${base}/api/topics/board/image?page=${page}&name=shot.png`, { method: 'PUT', body: Buffer.from('img') })
    return { status: res.status, body: await res.json() }
  }
  assert.deepEqual((await put('site/guide/modules/ROOT/pages/n.adoc')).body, { file: 'site/guide/modules/ROOT/images/shot.png', name: 'shot.png' })
  assert.equal(readFileSync(join(topics.worktree(root, 'board'), 'site/guide/modules/ROOT/images/shot.png'), 'utf8'), 'img')
  assert.equal((await put('manual/modules/ROOT/pages/index.adoc')).status, 400)
  assert.equal((await put('site/modules/ROOT/pages/n.adoc')).status, 400)
  // The marks pass a second after the new page.
  let changes
  for (const end = Date.now() + 5000; Date.now() < end; await new Promise((resolve) => setTimeout(resolve, 50))) {
    changes = (await call('GET', '/api/topics/board/changes')).body
    if (changes.pages['site/guide/modules/ROOT/pages/n.adoc']) break
  }
  assert.equal(changes.pages['site/guide/modules/ROOT/pages/n.adoc'], 'new')
  assert.equal(readFileSync(join(topics.worktree(root, 'board'), 'site/guide/modules/ROOT/pages/n.adoc'), 'utf8'), '= N\n:page-change: board\n\n')
})

test('checkpoints push to topic_branch and fetch goal; pending counts from goal', async (t) => {
  const { root, origin } = laidOut(t)
  await topics.open(root, { topic: 'board', title: 'Board', to: 'user:ana' }, quiet)
  const cp = checkpoints.create({ root, session: 'j.editor', log: () => {}, post: async () => {} })
  t.after(cp.stop)
  const wt = topics.worktree(root, 'board')
  writeFileSync(join(wt, 'site/guide/modules/ROOT/pages/index.adoc'), '= Start\n\nMore.\n')
  await cp.edited('board', 'ana')
  const sha = await cp.checkpoint('board')
  assert.equal(git(origin, 'rev-parse', 'spec/board'), sha)
  const tidy = await cp.tidy('board')
  assert.equal(tidy.base, git(root, 'rev-parse', 'origin/proposals'))
  await cp.tidyAbort('board')

  mkdirSync(join(topics.stateDir(root), 'comments'), { recursive: true })
  writeFileSync(join(topics.stateDir(root), 'comments', 'board.json'), JSON.stringify({ next: 2, comments: [{ id: 'c1', n: 1, by: 'ana', file: 'site/guide/modules/ROOT/pages/index.adoc', from: 3, to: 3, text: 'Why?', replies: [] }] }))
  const lines = await comments.pending(root)
  assert.match(lines.at(-1), new RegExp(`last saw ${git(root, 'rev-parse', 'origin/proposals').slice(0, 12)}`))
})

test('Check runs the config\'s playbook, main, vale command and audit', async (t) => {
  const { root } = laidOut(t)
  await topics.open(root, { topic: 'x', title: 'X' }, quiet)
  const wt = topics.worktree(root, 'x')
  writeFileSync(join(wt, 'site/guide/modules/ROOT/pages/index.adoc'), '= Start\n\nNew text.\n')
  mkdirSync(join(root, 'manual/node_modules/.bin'), { recursive: true })
  writeFileSync(join(root, 'manual/node_modules/.bin/antora'), '')
  const calls = []
  const playbooks = []
  const exec = async (cmd, args, opts) => {
    if (cmd === 'git') return run(cmd, args, opts)
    calls.push({ cmd, args, cwd: opts.cwd })
    if (cmd.endsWith('/antora')) {
      const pb = YAML.parse(readFileSync(args.at(-1), 'utf8'))
      playbooks.push({ ...pb, base: git(root, 'rev-parse', pb.content.sources[0].branches[0]) })
      return { code: 0, stdout: '', stderr: '' }
    }
    if (cmd.endsWith('/lint')) return { code: 0, stdout: ` ${args.at(-1)}\n 3:1  error  Say it plainly.  House.Plain\n`, stderr: '' }
    if (cmd === 'python3') return { code: 1, stdout: 'ERROR modules/ROOT/pages/index.adoc: dangling link -> gone.adoc\n', stderr: '' }
    return { code: 127, stdout: '', stderr: `no ${cmd}` }
  }
  const findings = await check({ root, topic: 'x', exec })
  const page = 'site/guide/modules/ROOT/pages/index.adoc'
  assert.deepEqual(findings, [
    { tool: 'vale', level: 'error', file: page, line: 3, column: 1, message: 'House.Plain: Say it plainly.' },
    { tool: 'docs audit', level: 'error', file: page, line: null, message: 'dangling link -> gone.adoc' },
  ])
  assert.deepEqual(calls.find((c) => c.cmd.endsWith('/lint')), { cmd: join(wt, 'bin/lint'), args: ['--strict', 'site/guide/modules/ROOT/pages/changes.adoc', page], cwd: wt })
  assert.deepEqual(calls.find((c) => c.cmd === 'python3').args.slice(1),
    ['site/guide', '--exclude', 'modules/ROOT/pages/changes.adoc', '--repo-url', 'https://example.test/guide/blob/trunk'])
  // Two builds of the guide's playbook, against proposals and trunk, with
  // changes.js added.
  assert.equal(playbooks.length, 2)
  for (const pb of playbooks) {
    assert.equal(pb.site.start_page, 'goal@guide::index.adoc')
    assert.equal(pb.asciidoc.attributes.house, 'Guide')
    assert.match(pb.antora.extensions[0].require, /\/standards\/extensions\/changes\.js$/)
    assert.equal(pb.antora.extensions[0].unmarked, 'error')
  }
  assert.deepEqual(playbooks.map((pb) => pb.base).sort(), [git(root, 'rev-parse', 'origin/proposals'), git(root, 'rev-parse', 'origin/trunk')].sort())
  assert.equal(git(root, 'branch', '--list', 'specboardcheck/*'), '')
})

test('Check skips vale and the audit when checks names neither', async (t) => {
  const { root } = fixture(t, { files: { ...FILES, 'specboard.yml': 'checks: {}\n' } })
  await topics.open(root, { topic: 'x', title: 'X' }, quiet)
  writeFileSync(join(topics.worktree(root, 'x'), 'docs/modules/ROOT/pages/manual.adoc'), '= Manual\n\nNew.\n')
  const calls = []
  const exec = async (cmd, args, opts) => {
    if (cmd === 'git') return run(cmd, args, opts)
    calls.push(cmd)
    return { code: 127, stdout: '', stderr: `no ${cmd}` }
  }
  await check({ root, topic: 'x', exec })
  assert.deepEqual(calls, [])
})

test('playbook reads paths from the playbook\'s own folder', () => {
  const text = 'site:\n  start_page: g::i.adoc\ncontent:\n  sources: [{url: ., start_path: guide}]\nantora:\n  extensions:\n  - ./ext/x.js\n  - require: ../std/changes.js\n'
  const pb = YAML.parse(playbook(text, { wt: '/w', root: '/r', topic: 't', base: 'b', out: '/o', path: 'site/pb.yml' }))
  assert.deepEqual(pb.antora.extensions, [{ require: '/w/site/ext/x.js' }, { require: '/w/std/changes.js', unmarked: 'error' }])
})
