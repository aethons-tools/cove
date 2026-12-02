// Builds a one-page book with the pinned Spring UI bundle (scripts/ui.sh,
// which fetches it once into build/) and our layer on it (ui/supplemental),
// and checks what the layer takes from the playbook: the accent colour and
// the related sites. See standards/README.md ("The UI").
'use strict'

const assert = require('node:assert/strict')
const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { test, before } = require('node:test')
const generateSite = require('@antora/site-generator')

const standards = path.join(__dirname, '..', '..')
const repo = path.join(standards, '..')
const bundle = path.join(repo, 'build', 'ui-spring.zip')

before(() => {
  execFileSync('bash', [path.join(standards, 'scripts', 'ui.sh'), bundle], { stdio: 'inherit' })
})

// page builds the prerelease fixture's current version with site.keys and
// returns its page's HTML.
async function page (keys = {}) {
  const out = fs.mkdtempSync(path.join(os.tmpdir(), 'book-ui-'))
  const playbook = {
    site: { title: 'Some books', start_page: 'book::index.adoc', keys },
    content: {
      sources: [{ url: repo, start_path: path.relative(repo, path.join(__dirname, 'prerelease', 'current')), branches: ['HEAD'] }],
    },
    ui: { bundle: { url: bundle }, supplemental_files: path.join(standards, 'ui', 'supplemental') },
    runtime: { fetch: false },
  }
  const file = path.join(out, 'antora-playbook.json')
  fs.writeFileSync(file, JSON.stringify(playbook))
  await generateSite(
    ['--playbook', file, '--to-dir', path.join(out, 'site'), '--cache-dir', path.join(out, '.cache'), '--quiet'],
    {}
  )
  const site = path.join(out, 'site')
  assert.ok(fs.existsSync(path.join(site, '_', 'css', 'book.css')), 'book.css is published')
  return fs.readFileSync(path.join(site, 'book', 'current', 'index.html'), 'utf8')
}

test('the layer replaces the theme\'s header and footer with ours', async () => {
  const html = await page()
  assert.match(html, /<a class="navbar-item book-brand" href="[^"]*">Some books<\/a>/, 'the site title is the brand')
  assert.match(html, /<link rel="stylesheet" href="[^"]*\/css\/book\.css">/)
  assert.match(html, /with Aethon's Tools' additions/)
  assert.doesNotMatch(html, /googletagmanager|spring\.io\/why-spring/, 'none of the theme\'s header or analytics')
  assert.doesNotMatch(html, /\bJam\b|jam-/, 'no brand of ours is hard-coded')
  assert.doesNotMatch(html, /--book-acc:/, 'the default accent stays in book.css')
  assert.doesNotMatch(html, /book-related/, 'no related sites unless the playbook lists them')
})

test('site.keys.book_accent sets the accent, light and dark', async () => {
  assert.match(
    await page({ book_accent: '#2a6fdb', book_accent_dark: '#7fb0ff' }),
    /<style>:root\{--book-acc:#2a6fdb;\}html\.dark-theme\{--book-acc:#7fb0ff;\}<\/style>/
  )
  assert.match(
    await page({ book_accent: '#2a6fdb' }),
    /<style>:root\{--book-acc:#2a6fdb;\}html\.dark-theme\{--book-acc:#2a6fdb;\}<\/style>/,
    'without book_accent_dark, dark uses the same accent'
  )
})

test('site.keys.related_sites links the related sites in the header', async () => {
  const html = await page({ related_sites: 'Other books=https://books.example.com; Process=https://process.example.com;broken' })
  const links = [...html.matchAll(/<a class="navbar-item book-related" href="([^"]+)">([^<]+)<\/a>/g)].map(([, url, name]) => [name, url])
  assert.deepEqual(links, [
    ['Other books', 'https://books.example.com'],
    ['Process', 'https://process.example.com'],
  ])
})
