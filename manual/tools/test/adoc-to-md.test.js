// adoc-to-md: the one-time conversion of an Antora book to a Markdown book
// (docs/modules/ROOT/pages/book-build.adoc, "Converting from AsciiDoc").
// Hermetic: converts a copy of fixture/adoc-to-md/repo (a repository with an
// architecture book in docs/, ROOT only, and a manual in manual/, with areas),
// and renders the result with the book build.
'use strict'

const assert = require('node:assert/strict')
const { spawnSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { test } = require('node:test')
const { adocId, convertPage } = require('../adoc-to-md')

const fixture = path.join(__dirname, 'fixture', 'adoc-to-md')
const script = path.join(__dirname, '..', 'adoc-to-md.js')

function files (dir, rel = '') {
  const out = []
  for (const e of fs.readdirSync(path.join(dir, rel), { withFileTypes: true })) {
    const p = rel ? `${rel}/${e.name}` : e.name
    if (e.isDirectory()) out.push(...files(dir, p))
    else out.push(p)
  }
  return out.sort()
}

// converted copies the fixture repository and converts its two books, the
// architecture book first, as the switch does. It returns the copy and what
// the tool printed.
function converted () {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'adoc-to-md-'))
  fs.cpSync(path.join(fixture, 'repo'), dir, { recursive: true })
  let stdout = ''
  for (const book of ['docs', 'manual']) {
    const r = spawnSync(process.execPath, [script, '--repo-root', dir, path.join(dir, book)], { encoding: 'utf8' })
    assert.equal(r.status, 0, r.stderr)
    assert.equal(r.stderr, '')
    stdout += r.stdout
  }
  return { dir, stdout }
}

const result = converted()
process.on('exit', () => fs.rmSync(result.dir, { recursive: true, force: true }))

// After an intended change, regenerate the expected tree and report (from
// manual/tools/test/fixture/adoc-to-md):
//   rm -rf /tmp/fx expected && cp -r repo /tmp/fx &&
//   (node ../../../adoc-to-md.js --repo-root /tmp/fx /tmp/fx/docs &&
//    node ../../../adoc-to-md.js --repo-root /tmp/fx /tmp/fx/manual) > report.txt && cp -r /tmp/fx expected
test('the fixture repository converts to the expected Markdown books', () => {
  const expected = path.join(fixture, 'expected')
  assert.deepEqual(files(result.dir), files(expected))
  for (const f of files(expected)) {
    assert.deepEqual(fs.readFileSync(path.join(result.dir, f)), fs.readFileSync(path.join(expected, f)), f)
  }
})

test('it prints what is left for a person', () => {
  assert.equal(result.stdout, fs.readFileSync(path.join(fixture, 'report.txt'), 'utf8'))
  for (const what of [/a table that doesn't fit a GitHub table/, /the id spot is on no heading/, /TIP: left as text/,
    /an attribute reference left as text/, /a mention of an old path it couldn't rewrite: docs\/modules\/ROOT\/pages\/gone\.adoc/,
    /deploy\/README\.md:5: a mention of an old path it couldn't rewrite: \.\.\/docs\/modules\/ROOT\/pages\/gone\.adoc/,
    /image-files\/DOCS\.md:3: a mention of an old path in a file the tool doesn't edit/,
    /scripts\/pages\.test\.sh:4: a mention of an old path in a test file with one it couldn't rewrite/,
    /a page name more than one page has: index\.adoc/]) {
    assert.match(result.stdout, what)
  }
})

test('both books render with the book build, with no errors, in both builds', async () => {
  const { catalog, render } = await import('../../bookbuild/index.js')
  for (const book of ['docs', 'manual/book']) {
    const c = catalog(path.join(result.dir, book))
    assert.deepEqual(c.messages, [], book)
    for (const build of ['team', 'customer']) {
      for (const [p, page] of c.pages) {
        const internal = page.front.internal || c.book.internal_areas.some((a) => p.startsWith(`${a}/`))
        if (build === 'customer' && internal) continue
        const r = await render(c, p, { build })
        assert.deepEqual(r.messages, [], `${book}/${p}, ${build} build`)
      }
    }
  }
})

test('Asciidoctor\'s generated ids', () => {
  const used = new Set()
  assert.equal(adocId('The model', used), '_the_model')
  assert.equal(adocId('The model', used), '_the_model_2')
  assert.equal(adocId('`jam serve`: the serve-config', used), '_jam_serve_the_serve_config')
  assert.equal(adocId('What it\'s for', used), '_what_its_for')
  assert.equal(adocId('A xref:x.adoc[link] and *bold*', used), '_a_link_and_bold')
})

test('a page converts on its own, with its containers nested', () => {
  const report = []
  const ctx = {
    report: (n, m) => report.push(`${n}: ${m}`),
    link: () => '',
    image: () => '',
    noHeading: () => {},
    removed: (t) => t
  }
  const page = convertPage('= Title\n:page-internal:\n\nifdef::internal[]\n[.internal]\n--\nNOTE: Inside.\n--\nendif::[]\n', ctx)
  assert.deepEqual(page.front, { internal: true })
  assert.equal(page.title, 'Title')
  assert.equal(page.body, ':::::internal\n\n::::internal\n\n:::note\n\nInside.\n\n:::\n\n::::\n\n:::::')
  assert.deepEqual(report, [])
})
