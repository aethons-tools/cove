import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { afterEach, beforeEach, describe, test } from 'node:test'
import { catalog, render } from '../index.js'
import { book, page } from './helpers.js'

// The stub mmdc: --version prints its version; a render writes an SVG of the
// source, logging it to calls.log, or fails on a source with "bad" in it.
const STUB = `
const fs = require('node:fs')
const path = require('node:path')
const args = process.argv.slice(2)
if (args[0] === '--version') { console.log('stub 1.0'); process.exit(0) }
const arg = (f) => args[args.indexOf(f) + 1]
const source = fs.readFileSync(arg('-i'), 'utf8')
const browser = JSON.parse(fs.readFileSync(arg('-p'), 'utf8')).executablePath
fs.appendFileSync(path.join(__dirname, 'calls.log'), browser + '\\n')
if (source.includes('bad')) { console.error('Parse error on line 2: bad'); process.exit(1) }
fs.writeFileSync(arg('-o'), '<svg xmlns="http://www.w3.org/2000/svg" width="100%" viewBox="0 0 120 40"><text>' + source.trim() + '</text></svg>')
`

const FENCE = '```mermaid alt="A to B"\ngraph LR\n  A --> B\n```'

let dir, diagrams
beforeEach(() => {
  dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bookbuild-diagrams-'))
  fs.writeFileSync(path.join(dir, 'mmdc.cjs'), STUB)
  fs.writeFileSync(path.join(dir, 'chrome'), '')
  process.env.JAM_BROWSER = path.join(dir, 'chrome')
  diagrams = { cache_dir: path.join(dir, 'cache'), mmdc: path.join(dir, 'mmdc.cjs'), kit_browser: path.join(dir, 'no-kit-chrome') }
})
afterEach(() => {
  delete process.env.JAM_BROWSER
  fs.rmSync(dir, { recursive: true, force: true })
})
const calls = () => (fs.existsSync(path.join(dir, 'calls.log')) ? fs.readFileSync(path.join(dir, 'calls.log'), 'utf8').trim().split('\n') : [])

// one renders area/a.md of a book whose page has body.
async function one (body, options = {}) {
  const c = catalog(book({ 'nav.md': '* [](area/a.md)\n', 'area/a.md': page(body) }))
  return { c, r: await render(c, 'area/a.md', { build: 'team', diagrams, ...options }) }
}
const level = (r, l) => r.messages.filter((m) => m.level === l)

describe('diagrams', () => {
  test('renders a fence to an SVG image beside the page, with alt as its title', async () => {
    const { c, r } = await one(`Before.\n\n${FENCE}\n`)
    assert.deepEqual(r.messages, [])
    const [svgPath] = r.files
    assert.match(svgPath, /^area\/_diagrams\/[0-9a-f]{20}\.svg$/)
    assert.ok(r.html.includes(`<p><img src="${svgPath.slice('area/'.length)}" alt="A to B"></p>`), r.html)
    const svg = c.files.get(svgPath).read().toString()
    assert.match(svg, /^<svg width="120" height="40" xmlns="http:\/\/www\.w3\.org\/2000\/svg" viewBox="0 0 120 40"><title>A to B<\/title><text>graph LR\n {2}A --> B<\/text>/)
    assert.deepEqual(calls(), [process.env.JAM_BROWSER])
  })

  test('caches a render by its source and mmdc\'s version', async () => {
    await one(FENCE)
    const { r } = await one(`${FENCE}\n\n${FENCE}\n`)
    assert.deepEqual(r.messages, [])
    assert.equal(calls().length, 1)
    assert.equal(fs.readdirSync(diagrams.cache_dir).length, 1)
    // A cached diagram needs no Chrome.
    delete process.env.JAM_BROWSER
    assert.deepEqual((await one(FENCE)).r.messages, [])
    await one('```mermaid alt="Other"\ngraph TD\n  C --> D\n```')
    assert.equal(calls().length, 1)
  })

  test('a fence with no alt is an error on its line', async () => {
    const { r } = await one('Text.\n\n```mermaid\ngraph LR\n  A --> B\n```\n')
    assert.deepEqual(level(r, 'error').map((m) => [m.file, m.line, m.message]),
      [['area/a.md', 7, 'a mermaid fence needs alt="…", the image\'s alt text and the SVG\'s title']])
    assert.deepEqual(r.files, [])
    assert.deepEqual(calls(), [])
  })

  test('a diagram mmdc can\'t render is an error on its line, with mmdc\'s', async () => {
    const { r } = await one('```mermaid alt="Broken"\ngraph LR\n  bad\n```\n')
    const [e] = level(r, 'error')
    assert.equal(e.file, 'area/a.md')
    assert.equal(e.line, 5)
    assert.match(e.message, /^mmdc failed to render the diagram:\nParse error on line 2: bad$/)
    assert.deepEqual(r.files, [])
  })

  test('with no Chrome, a diagram not in the cache is an error', async () => {
    delete process.env.JAM_BROWSER
    const { r } = await one(FENCE)
    assert.match(level(r, 'error')[0].message, /^no headless Chrome to render the diagram/)
    assert.deepEqual(calls(), [])
  })

  test('with no Chrome and missing_browser: note, the source with a note, and one warning a build', async () => {
    delete process.env.JAM_BROWSER
    diagrams.missing_browser = 'note'
    const { r } = await one(`${FENCE}\n\n${FENCE}\n`)
    assert.deepEqual(level(r, 'error'), [])
    assert.deepEqual(level(r, 'warning').map((m) => [m.line, m.message]), [[5, 'no headless Chrome: diagrams not drawn or checked']])
    assert.equal(r.html.split('<div class="note"><p>Diagram not drawn: no headless Chrome</p></div>\n<pre><code class="language-mermaid">graph LR\n  A --> B\n</code></pre>').length, 3, r.html)
    assert.deepEqual(r.files, [])
    // The same diagrams option is the same build: no second warning.
    assert.deepEqual((await one(FENCE)).r.messages, [])
    // alt is still required.
    assert.equal(level((await one('```mermaid\ngraph LR\n```')).r, 'error').length, 1)
    assert.deepEqual(calls(), [])
  })

  test('a diagram inside :::internal is dropped with it in the customer build', async () => {
    const body = `:::internal\n${FENCE}\n:::\n`
    const team = await one(body)
    assert.equal(team.r.files.length, 1)
    assert.match(team.r.html, /<div class="internal"><p><img src="_diagrams\//)
    const customer = await one(body, { build: 'customer' })
    assert.deepEqual(customer.r.messages, [])
    assert.deepEqual(customer.r.files, [])
    assert.doesNotMatch(customer.r.html, /img|mermaid/)
  })

  test('missing_browser must be error or note', async () => {
    await assert.rejects(one(FENCE, { diagrams: { ...diagrams, missing_browser: 'skip' } }), /missing_browser is skip/)
  })
})
