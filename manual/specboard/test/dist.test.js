// bin/specboard as `just specboard-dist` builds it into dist/: its commands,
// its .js dispatch, and the server it starts, with only lib/ beside it.
// Skipped when there is no dist/.
import assert from 'node:assert/strict'
import { execFileSync, spawn } from 'node:child_process'
import { once } from 'node:events'
import { copyFileSync, existsSync, mkdirSync, readFileSync, readdirSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import test from 'node:test'
import { fileURLToPath } from 'node:url'
import { fixture } from './fixture.js'

const DIST = fileURLToPath(new URL('../dist/', import.meta.url))
const BIN = join(DIST, 'bin', 'specboard')
const skip = !existsSync(BIN) && 'no dist/: run just specboard-dist'
const INDEX = 'manual/modules/ROOT/pages/index.adoc'
// The headless Chrome diagrams.js runs mmdc with.
const browser = process.env.JAM_BROWSER || ['/opt/chrome-headless-shell/chrome-headless-shell'].find(existsSync)

const version = (pkg) => JSON.parse(readFileSync(join(DIST, 'lib', 'books', 'node_modules', pkg, 'package.json'), 'utf8')).version

test('--version prints its version, Antora\'s and mermaid-cli\'s', { skip }, () => {
  const own = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8')).version
  assert.equal(execFileSync(BIN, ['--version'], { encoding: 'utf8' }), `specboard ${own}\nantora ${version('antora')}\n@mermaid-js/mermaid-cli ${version('@mermaid-js/mermaid-cli')}\n`)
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

// serve starts bin/specboard on root, from another folder, and returns its
// URL; the server stops when the test ends.
async function serve (t, root, cwd) {
  const server = spawn(BIN, ['--root', root, '--to', 'user:x', '--port', '0'], { cwd, env: { ...process.env, ...(browser && { JAM_BROWSER: browser }) } })
  let out = ''
  server.stdout.on('data', (d) => { out += d })
  server.stderr.on('data', (d) => { out += d })
  const exited = once(server, 'exit')
  // After hooks run in the order they were added: the fixture's first.
  t.after(async () => {
    server.kill()
    await exited
  })
  for (const end = Date.now() + 60_000; Date.now() < end && server.exitCode === null;) {
    const port = /serving .* on http:\/\/127\.0\.0\.1:(\d+)\//.exec(out)?.[1]
    if (port) return { base: `http://127.0.0.1:${port}`, output: () => out }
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
  const diagram = browser ? '\n[mermaid,alt="A flow"]\n----\ngraph LR\n  a --> b\n----\n' : ''
  writeFileSync(join(wt, INDEX), `= About\n\n[.internal]\nNew text.\n${diagram}`)
  const { base, output } = await serve(t, root, tmp)
  const res = await (await fetch(`${base}/api/topics/x/check`, { method: 'POST', body: '{}' })).json()
  const findings = JSON.stringify(res.findings, null, 1) + output()
  // Each build ran: against goal, changes.js finds the new text unmarked;
  // the fixture's main has no books.
  assert.ok(!res.findings.some((f) => f.tool === 'check' || /build failed|not installed|Cannot find|mmdc|Chrome/.test(f.message)), findings)
  assert.ok(res.findings.some((f) => f.tool === 'changes.js' && f.file === INDEX && f.against === 'goal' && /no mark/.test(f.message)), findings)
  assert.ok(res.findings.some((f) => f.tool === 'antora' && /start path 'manual' does not exist .*main/.test(f.message)), findings)
  if (!browser) return t.skip('no headless Chrome: set JAM_BROWSER')
  assert.ok(readdirSync(join(root, 'manual', 'build', 'diagrams')).some((f) => f.endsWith('.svg')), findings)
})
