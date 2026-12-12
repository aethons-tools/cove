// bin/specboard as `just specboard-dist` builds it into dist/: its commands,
// its .js dispatch, and the server it starts, with only lib/ beside it.
// Skipped when there is no dist/.
import assert from 'node:assert/strict'
import { execFile, execFileSync, spawn, spawnSync } from 'node:child_process'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { copyFileSync, existsSync, mkdirSync, readFileSync, readdirSync, readlinkSync, realpathSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { FILES, fixture, git } from './fixture.js'

const DIST = fileURLToPath(new URL('../dist/', import.meta.url))
const BIN = join(DIST, 'bin', 'specboard')
const skip = !existsSync(BIN) && 'no dist/: run just specboard-dist'
const INDEX = 'manual/modules/ROOT/pages/index.adoc'
// The headless Chrome diagrams.js runs mmdc with.
const browser = process.env.JAM_BROWSER || ['/opt/chrome-headless-shell/chrome-headless-shell'].find(existsSync)

const version = (pkg) => JSON.parse(readFileSync(join(DIST, 'lib', 'books', 'node_modules', pkg, 'package.json'), 'utf8')).version

test('--version prints its version, unified\'s, Antora\'s and mermaid-cli\'s', { skip }, () => {
  const own = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8')).version
  assert.equal(execFileSync(BIN, ['--version'], { encoding: 'utf8' }), `specboard ${own}\nunified ${version('unified')}\nantora ${version('antora')}\n@mermaid-js/mermaid-cli ${version('@mermaid-js/mermaid-cli')}\n`)
})

test('lib/bookbuild/ is the book build, without its tests, and finds its packages in lib/books/', { skip }, () => {
  const lib = join(DIST, 'lib', 'bookbuild')
  for (const f of ['index.js', 'site.js', 'render.js', 'catalog.js', 'package.json', 'ui/book.css']) assert.ok(existsSync(join(lib, f)), f)
  assert.ok(!existsSync(join(lib, 'test')))
  assert.equal(readlinkSync(join(lib, 'node_modules')), join('..', 'books', 'node_modules'))
  assert.equal(realpathSync(join(lib, 'node_modules', 'unified')), realpathSync(join(DIST, 'lib', 'books', 'node_modules', 'unified')))
})

// A Markdown book in docs/, as test/cli.test.js has it.
const BOOK = {
  'docs/book.yml': 'name: architecture\ntitle: Architecture\n',
  'docs/nav.md': '* [](INDEX.md)\n',
  'docs/INDEX.md': '---\nsummary: The map.\n---\n# Index\n\nOne.\n',
  'docs/changes.md': '---\n---\n# Changes\n\n## COV-1: A change\n\nIt changes.\n',
}

test('build and site run the book build from lib/bookbuild/', { skip, timeout: 120_000 }, (t) => {
  const { root, tmp } = fixture(t, { files: { ...FILES, ...BOOK } })
  const run = (args) => {
    const r = spawnSync(BIN, args, { cwd: tmp, encoding: 'utf8' })
    return { code: r.status, out: r.stdout, err: r.stderr }
  }
  git(root, 'checkout', '--quiet', '-b', 'topic', 'origin/goal')
  writeFileSync(join(root, 'docs', 'INDEX.md'), '---\nsummary: The map.\n---\n# Index\n\nOne.\n\nTwo.\n')
  const unmarked = run(['build', '--root', root, '--against', 'origin/goal', '--json'])
  assert.equal(unmarked.code, 1, unmarked.err)
  assert.ok(unmarked.out.includes('{"level":"error","file":"docs/INDEX.md","line":8,"message":"changed text with no mark: \\"Two.\\""}'), unmarked.out)
  const out = join(tmp, 'site')
  const site = run(['site', '--root', root, '--customer', '--out', out])
  // No release branch: no site.
  assert.equal(site.code, 2, site.err + site.out)
  git(root, 'branch', 'release', 'origin/goal')
  const team = run(['site', '--root', root, '--out', out])
  assert.equal(team.code, 0, team.err + team.out)
  assert.deepEqual(JSON.parse(readFileSync(join(out, 'catalog.json'), 'utf8')).books[0].versions.map((v) => v.name), ['released', 'goal'])
  assert.ok(existsSync(join(out, 'pagefind')))
})

test('a .js file runs as under node: process.argv is the executable, the file and its arguments', { skip }, (t) => {
  const { tmp } = fixture(t)
  const file = join(tmp, 'argv.js')
  writeFileSync(file, 'console.log(JSON.stringify(process.argv))\n')
  assert.deepEqual(JSON.parse(execFileSync(BIN, [file, 'a', '--b'], { encoding: 'utf8' })), [BIN, file, 'a', '--b'])
  // As diagrams.js runs mmdc.
  const mmdc = join(DIST, 'lib', 'books', 'node_modules', '@mermaid-js', 'mermaid-cli', 'src', 'cli.js')
  assert.equal(execFileSync(BIN, [mmdc, '--version'], { encoding: 'utf8' }).trim(), version('@mermaid-js/mermaid-cli'))
})

test('a .js file that throws exits 1, as under node', { skip }, (t) => {
  const { tmp } = fixture(t)
  const file = join(tmp, 'throws.js')
  writeFileSync(file, 'throw new Error("boom")\n')
  const r = spawnSync(BIN, [file], { encoding: 'utf8' })
  assert.equal(r.status, 1)
  assert.match(r.stderr, /Error: boom/)
})

test('it runs with the proxy from the environment and the system\'s CAs, as just specboard does', { skip }, async (t) => {
  const { tmp } = fixture(t)
  // The fetch tunnels through the proxy; this one only notes where to.
  let seen = null
  const proxy = createServer()
  proxy.on('connect', (req, socket) => {
    seen = req.url
    socket.end('HTTP/1.1 502 Bad Gateway\r\n\r\n')
  })
  await new Promise((resolve) => proxy.listen(0, '127.0.0.1', resolve))
  t.after(() => proxy.close())
  const file = join(tmp, 'fetch.js')
  writeFileSync(file, 'console.log(process.env.NODE_OPTIONS)\nawait fetch("http://specboard.invalid/x").catch(() => {})\n')
  const env = Object.fromEntries(Object.entries(process.env).filter(([k]) => !/^(https?_proxy|no_proxy|node_use_env_proxy|node_options)$/i.test(k)))
  env.HTTP_PROXY = `http://127.0.0.1:${proxy.address().port}`
  const out = await new Promise((resolve, reject) => execFile(BIN, [file], { env, encoding: 'utf8' }, (err, stdout) => err ? reject(err) : resolve(stdout)))
  assert.equal(out.trim(), '--use-system-ca --disable-warning=UNDICI-EHPA')
  assert.equal(seen, 'specboard.invalid:80')
})

test('a signal to its process group stops the server cleanly, as keep_stop, Ctrl-C and closing the terminal send it', { skip, timeout: 180_000 }, async (t) => {
  for (const sig of ['SIGTERM', 'SIGINT', 'SIGHUP']) {
    const { root, tmp } = fixture(t)
    const { server, exited, output } = await serve(t, root, tmp)
    process.kill(-server.pid, sig)
    const [code, signal] = await exited
    assert.deepEqual([code, signal], [0, null], `${sig}: ${output()}`)
  }
})

test('the server stops when bin/specboard is killed', { skip, timeout: 120_000 }, async (t) => {
  const { root, tmp } = fixture(t)
  const { server, base, output } = await serve(t, root, tmp)
  server.kill('SIGKILL')
  const up = () => fetch(base + '/api/topics').then(() => true, () => false)
  for (const end = Date.now() + 10_000; Date.now() < end && await up();) await new Promise((resolve) => setTimeout(resolve, 100))
  assert.equal(await up(), false, output())
})

// serve starts bin/specboard on root, from another folder, and returns its
// URL; the server stops when the test ends.
async function serve (t, root, cwd) {
  // In its own process group, as keep_start starts it.
  const server = spawn(BIN, ['--root', root, '--to', 'user:x', '--port', '0'], { cwd, detached: true, env: { ...process.env, ...(browser && { JAM_BROWSER: browser }) } })
  let out = ''
  server.stdout.on('data', (d) => { out += d })
  server.stderr.on('data', (d) => { out += d })
  const exited = once(server, 'exit')
  // After hooks run in the order they were added: the fixture's first.
  t.after(async () => {
    try { process.kill(-server.pid, 'SIGTERM') } catch {}
    await exited
  })
  for (const end = Date.now() + 60_000; Date.now() < end && server.exitCode === null;) {
    const port = /serving .* on http:\/\/127\.0\.0\.1:(\d+)\//.exec(out)?.[1]
    if (port) return { base: `http://127.0.0.1:${port}`, output: () => out, server, exited }
    await new Promise((resolve) => setTimeout(resolve, 50))
  }
  assert.fail(`bin/specboard is not serving:\n${out}`)
}

test('the server from dist/ serves the screen and renders a page with a Mermaid block', { skip, timeout: 120_000 }, async (t) => {
  const { root, tmp } = fixture(t)
  execFileSync(BIN, ['new', 'x', '--title', 'X', '--root', root], { cwd: tmp })
  const { base, output } = await serve(t, root, tmp)
  for (const path of ['/', '/style.css', '/preview.html']) {
    assert.equal(await (await fetch(base + path)).text(), readFileSync(new URL(`../client${path === '/' ? '/index.html' : path}`, import.meta.url), 'utf8'))
  }
  assert.match(await (await fetch(base + '/app.js')).text(), /CodeMirror|cm-/)

  const text = '= About\n\n[.internal]\nTeam only.\n\n[mermaid,alt="A flow"]\n----\ngraph LR\n  a --> b\n----\n'
  const render = async (diagrams) => (await fetch(`${base}/api/topics/x/render`, { method: 'POST', body: JSON.stringify({ file: INDEX, text, diagrams }) })).json()
  const draft = await render(false)
  assert.equal(draft.diagrams, 'draft', output())
  assert.match(draft.html, /class="paragraph internal specboard-line-4\b/)
  if (!browser) return t.skip('no headless Chrome: set JAM_BROWSER')
  const out = await render(true)
  assert.equal(out.diagrams, 'rendered', output())
  const src = /<img src="(_images\/_diagrams\/[0-9a-f]+\.svg)" alt="A flow">/.exec(out.html)?.[1]
  assert.ok(src, out.html)
  const svg = await (await fetch(new URL(src, `${base}/site/x${out.url}`))).text()
  assert.match(svg, /<title>A flow<\/title>/)
  assert.match(svg, /<svg/)
})

test('Check builds the books with bin/specboard build', { skip, timeout: 120_000 }, async (t) => {
  // Only the books' build, with lib/'s extensions: no Vale or audit.
  const { root, tmp } = fixture(t, { yml: 'checks: {}\n' })
  mkdirSync(join(root, 'manual', 'build'), { recursive: true })
  copyFileSync(join(DIST, 'ui-bundle.zip'), join(root, 'manual', 'build', 'ui-spring.zip'))
  execFileSync(BIN, ['new', 'x', '--title', 'X', '--root', root], { cwd: tmp })
  const wt = join(root, '.specboard', 'worktrees', 'x')
  const ext = join(DIST, 'lib', 'standards', 'extensions')
  writeFileSync(join(wt, 'manual', 'antora-playbook.yml'), `site:
  title: Books
content:
  sources:
  - url: ..
    start_path: manual
  - url: ..
    start_path: docs
antora:
  extensions:
  - require: ${join(ext, 'diagrams.js')}
asciidoc:
  extensions:
  - ${join(ext, 'internal-blocks.js')}
`)
  // With Chrome, the build draws a diagram: mmdc runs as bin/specboard <cli.js>.
  // Without, lib/'s diagrams.js shows its source (missing_browser: note).
  writeFileSync(join(wt, INDEX), '= About\n\n[.internal]\nNew text.\n\n[mermaid,alt="A flow"]\n----\ngraph LR\n  a --> b\n----\n')
  const { base, output } = await serve(t, root, tmp)
  const res = await (await fetch(`${base}/api/topics/x/check`, { method: 'POST', body: '{}' })).json()
  const findings = JSON.stringify(res.findings, null, 1) + output()
  // Each build ran: against goal, changes.js finds the new text unmarked;
  // the fixture's main has no books.
  assert.ok(!res.findings.some((f) => f.tool === 'check' || /build failed|not installed|Cannot find|mmdc|to render diagrams/.test(f.message)), findings)
  assert.ok(res.findings.some((f) => f.tool === 'changes.js' && f.file === INDEX && f.against === 'goal' && /no mark/.test(f.message)), findings)
  assert.ok(res.findings.some((f) => f.tool === 'antora' && /start path 'manual' does not exist .*main/.test(f.message)), findings)
  const noChrome = res.findings.filter((f) => f.tool === 'antora' && /no headless Chrome/.test(f.message))
  if (!browser) return assert.deepEqual(noChrome, [{ tool: 'antora', level: 'warning', file: null, line: null, message: 'no headless Chrome: diagrams not drawn or checked' }], findings)
  assert.deepEqual(noChrome, [], findings)
  assert.ok(readdirSync(join(root, 'manual', 'build', 'diagrams')).some((f) => f.endsWith('.svg')), findings)
})
