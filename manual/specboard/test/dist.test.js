// bin/specboard as `just specboard-dist` builds it into dist/: its commands,
// its .js dispatch, and the server it starts, with only lib/ beside it.
// Skipped when there is no dist/.
import assert from 'node:assert/strict'
import { execFile, execFileSync, spawn, spawnSync } from 'node:child_process'
import { createServer } from 'node:http'
import { once } from 'node:events'
import { existsSync, mkdirSync, readFileSync, readdirSync, readlinkSync, realpathSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { FILES, fixture, git } from './fixture.js'

const DIST = fileURLToPath(new URL('../dist/', import.meta.url))
const BIN = join(DIST, 'bin', 'specboard')
const skip = !existsSync(BIN) && 'no dist/: run just specboard-dist'
const INDEX = 'metafore/books/architecture/INDEX.md'
// The headless Chrome diagrams.js runs mmdc with.
const browser = process.env.JAM_BROWSER || ['/opt/chrome-headless-shell/chrome-headless-shell'].find(existsSync)

const BOOKS = join(DIST, 'lib', 'books', 'node_modules')
const version = (pkg) => JSON.parse(readFileSync(join(BOOKS, pkg, 'package.json'), 'utf8')).version

const run = (args, cwd) => {
  const r = spawnSync(BIN, args, { cwd, encoding: 'utf8' })
  return { code: r.status, out: r.stdout, err: r.stderr }
}

test('--version prints its version, unified\'s and mermaid-cli\'s', { skip }, () => {
  const own = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8')).version
  assert.equal(execFileSync(BIN, ['--version'], { encoding: 'utf8' }), `specboard ${own}\nunified ${version('unified')}\n@mermaid-js/mermaid-cli ${version('@mermaid-js/mermaid-cli')}\n`)
})

test('its usage is serve, new, open, tidy, build, site and --version', { skip }, (t) => {
  const { tmp } = fixture(t)
  const r = run([], tmp)
  assert.equal(r.code, 2)
  assert.deepEqual([...r.err.matchAll(/^(?:usage:|\s+) specboard (\S+)/gm)].map((m) => m[1]), ['serve', 'new', 'open', 'tidy', 'build', 'site', '--version'])
})

test('dist/ holds no Antora, AsciiDoc extensions or UI bundle', { skip }, () => {
  assert.deepEqual(readdirSync(DIST).sort(), ['bin', 'lib'])
  assert.deepEqual(readdirSync(join(DIST, 'lib')).sort(), ['bookbuild', 'books', 'specboard'])
  for (const pkg of ['antora', '@antora', '@asciidoctor', 'downdoc']) assert.ok(!existsSync(join(BOOKS, pkg)), pkg)
  // The rest of manual/'s packages, at the versions its lockfile pins.
  const lock = JSON.parse(readFileSync(new URL('../../package-lock.json', import.meta.url), 'utf8')).packages
  for (const pkg of ['unified', 'remark-parse', 'rehype-stringify', 'pagefind', 'yaml', '@mermaid-js/mermaid-cli', 'puppeteer']) {
    assert.equal(version(pkg), lock[`node_modules/${pkg}`].version, pkg)
  }
})

test('lib/bookbuild/ is the book build, without its tests, and finds its packages in lib/books/', { skip }, () => {
  const lib = join(DIST, 'lib', 'bookbuild')
  for (const f of ['index.js', 'site.js', 'render.js', 'catalog.js', 'package.json', 'ui/book.css']) assert.ok(existsSync(join(lib, f)), f)
  assert.ok(!existsSync(join(lib, 'test')))
  assert.equal(readlinkSync(join(lib, 'node_modules')), join('..', 'books', 'node_modules'))
  assert.equal(realpathSync(join(lib, 'node_modules', 'unified')), realpathSync(join(BOOKS, 'unified')))
})

test('build and site run the book build from lib/bookbuild/', { skip, timeout: 120_000 }, (t) => {
  // The help book alone, which builds with no error.
  const { root, seed, tmp } = fixture(t, { files: Object.fromEntries(Object.entries(FILES).filter(([f]) => !f.startsWith('metafore/books/architecture/'))) })
  const clean = run(['build', '--root', root, '--json'], tmp)
  assert.equal(clean.code, 0, clean.err + clean.out)
  const out = join(tmp, 'site')
  // No release branch: no site.
  const none = run(['site', '--root', root, '--customer', '--out', out], tmp)
  assert.equal(none.code, 2, none.err + none.out)
  git(seed, 'push', '--quiet', 'origin', 'main:release')
  git(root, 'fetch', '--quiet', 'origin')
  const team = run(['site', '--root', root, '--out', out], tmp)
  assert.equal(team.code, 0, team.err + team.out)
  assert.deepEqual(JSON.parse(readFileSync(join(out, 'catalog.json'), 'utf8')).books[0].versions.map((v) => v.name), ['released', 'next'])
  assert.ok(existsSync(join(out, 'pagefind')))

  // A broken link is an error at its file and line.
  mkdirSync(join(root, 'metafore/books/architecture'), { recursive: true })
  writeFileSync(join(root, 'metafore/books/architecture/book.yml'), FILES['metafore/books/architecture/book.yml'])
  writeFileSync(join(root, INDEX), '---\nsummary: The map.\n---\n# Index\n\nOne, and [gone](gone.md).\n')
  const broken = run(['build', '--root', root, '--json'], tmp)
  assert.equal(broken.code, 1, broken.err)
  assert.ok(broken.out.includes(`{"level":"error","file":"${INDEX}","line":6,"message":"link to a page that isn't there: gone.md"}`), broken.out)
})

test('a .js file runs as under node: process.argv is the executable, the file and its arguments', { skip }, (t) => {
  const { tmp } = fixture(t)
  const file = join(tmp, 'argv.js')
  writeFileSync(file, 'console.log(JSON.stringify(process.argv))\n')
  assert.deepEqual(JSON.parse(execFileSync(BIN, [file, 'a', '--b'], { encoding: 'utf8' })), [BIN, file, 'a', '--b'])
  // As diagrams.js runs mmdc.
  const mmdc = join(BOOKS, '@mermaid-js', 'mermaid-cli', 'src', 'cli.js')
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
  const up = () => fetch(base + '/api/requests').then(() => true, () => false)
  for (const end = Date.now() + 10_000; Date.now() < end && await up();) await new Promise((resolve) => setTimeout(resolve, 100))
  assert.equal(await up(), false, output())
})

// serve starts `bin/specboard serve` on root, from another folder, and
// returns its URL; the server stops when the test ends.
async function serve (t, root, cwd) {
  // In its own process group, as keep_start starts it.
  const server = spawn(BIN, ['serve', '--root', root, '--port', '0'], { cwd, detached: true, env: { ...process.env, ...(browser && { JAM_BROWSER: browser }) } })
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

const post = async (base, path, body = {}) => (await fetch(base + path, { method: 'POST', headers: { 'content-type': 'application/json' }, body: JSON.stringify(body) })).json()

test('the server from dist/ serves the screen and renders a page with the request applied and a Mermaid block', { skip, timeout: 120_000 }, async (t) => {
  const { root, tmp } = fixture(t)
  const opened = run(['open', 'COV-1', '--root', root], tmp)
  assert.equal(opened.code, 0, opened.err)
  const { base, output } = await serve(t, root, tmp)
  for (const path of ['/', '/style.css', '/preview.html']) {
    assert.equal(await (await fetch(base + path)).text(), readFileSync(new URL(`../client${path === '/' ? '/index.html' : path}`, import.meta.url), 'utf8'))
  }
  assert.match(await (await fetch(base + '/app.js')).text(), /CodeMirror|cm-/)
  // The books' style sheet, from lib/bookbuild/ui/.
  assert.equal(await (await fetch(base + '/ui/markdown/book.css')).text(), readFileSync(join(DIST, 'lib', 'bookbuild', 'ui', 'book.css'), 'utf8'))

  const manual = await post(base, '/api/requests/COV-1/render', { file: 'architecture/manual.md' })
  assert.match(manual.html, /<ins class="overlay-new"[^>]*><span[^>]*>two<\/span><\/ins>/, output())

  const page = 'architecture/manual-diagrams.md'
  const draft = await post(base, '/api/requests/COV-1/render', { file: page })
  assert.deepEqual([draft.diagrams, draft.mermaid], ['draft', true], output())
  if (!browser) return t.skip('no headless Chrome: set JAM_BROWSER')
  const out = await post(base, '/api/requests/COV-1/render', { file: page, diagrams: true })
  assert.equal(out.diagrams, 'rendered', output())
  const src = /<img src="([^"]*_diagrams\/[0-9a-f]+\.svg)" alt="A to B"/.exec(out.html)?.[1]
  assert.ok(src, out.html)
  const svg = await (await fetch(new URL(src, `${base}/site/COV-1${out.url}`))).text()
  assert.match(svg, /<svg/)
})

test('Check builds the books with bin/specboard build, and runs the request tooling in the bundled worker', { skip, timeout: 120_000 }, async (t) => {
  // Only the book build: no Vale or audit.
  const { root, tmp } = fixture(t, { yml: 'checks: {}\n' })
  assert.equal(run(['open', 'COV-1', '--root', root], tmp).code, 0)
  // A page COV-1 removes, at a hash it no longer has: the request check, in
  // the bundled worker, finds it stale.
  const yml = join(root, '.specboard/worktrees/COV-1/metafore/requests/COV-1/request.yml')
  writeFileSync(yml, readFileSync(yml, 'utf8').replace(/^slots:/m, `removes:\n  architecture/orphan.md: sha256:${'0'.repeat(64)}\nslots:`))
  const { base, output } = await serve(t, root, tmp)
  const res = await post(base, '/api/requests/COV-1/check')
  const findings = JSON.stringify(res.findings, null, 1) + output()
  assert.ok(!res.findings.some((f) => f.tool === 'check' || /build failed|not installed|Cannot find|mmdc|check worker/.test(f.message)), findings)
  assert.ok(res.findings.some((f) => f.tool === 'request check' && /^stale: .*removes architecture\/orphan\.md/.test(f.message)), findings)
  assert.ok(res.findings.some((f) => f.tool === 'book build' && f.file === INDEX && /gone\.md/.test(f.message)), findings)
  const noChrome = res.findings.filter((f) => /no headless Chrome/.test(f.message))
  if (!browser) return assert.equal(noChrome.length, 1, findings)
  assert.deepEqual(noChrome, [], findings)
  assert.ok(readdirSync(join(root, 'manual', 'build', 'diagrams')).some((f) => f.endsWith('.svg')), findings)
})
