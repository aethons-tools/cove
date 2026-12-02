// Builds the prerelease fixture (prerelease/: one component in two versions,
// current and goal) with Antora and checks which version the site opens on,
// with and without extensions/prerelease.js. Hermetic: the content is read
// from this repo's working tree and the UI from test/ui. See standards/README.md.
'use strict'

const assert = require('node:assert/strict')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')
const { test } = require('node:test')
const generateSite = require('@antora/site-generator')

const here = path.join(__dirname, 'prerelease')
const repo = path.join(__dirname, '..', '..', '..')
const prerelease = path.join(__dirname, '..', 'prerelease.js')

// build builds the fixture with the given prerelease.js config (none: without
// the extension) and returns the site's dir.
async function build (config) {
  const out = fs.mkdtempSync(path.join(os.tmpdir(), 'book-prerelease-'))
  const playbook = {
    site: { title: 'Prerelease', start_page: 'book::index.adoc' },
    content: {
      sources: [
        {
          url: repo,
          start_paths: ['current', 'goal'].map((v) => path.relative(repo, path.join(here, v))),
          branches: ['HEAD'],
        },
      ],
    },
    antora: { extensions: config ? [{ require: prerelease, ...config }] : [] },
    ui: { bundle: { url: path.join(__dirname, 'ui'), snapshot: true } },
    runtime: { fetch: false },
  }
  const file = path.join(out, 'antora-playbook.json')
  fs.writeFileSync(file, JSON.stringify(playbook))
  await generateSite(
    ['--playbook', file, '--to-dir', path.join(out, 'site'), '--cache-dir', path.join(out, '.cache'), '--quiet'],
    {}
  )
  return path.join(out, 'site')
}

// opensOn returns the version the site's start page redirects to.
function opensOn (site) {
  const html = fs.readFileSync(path.join(site, 'index.html'), 'utf8')
  return html.match(/url=book\/([^/]+)\/index\.html/)?.[1]
}

test('without it, Antora opens on goal', async () => {
  assert.equal(opensOn(await build()), 'goal')
})

test('the listed versions are prereleases: the site opens on another', async () => {
  const site = await build({ versions: ['goal'] })
  assert.equal(opensOn(site), 'current')
  assert.ok(fs.existsSync(path.join(site, 'book', 'goal', 'index.html')), 'the prerelease is still published')
})

test('components limits it to those components', async () => {
  assert.equal(opensOn(await build({ versions: ['goal'], components: ['other'] })), 'goal')
  assert.equal(opensOn(await build({ versions: ['goal'], components: ['book'] })), 'current')
})

test('a config without versions fails', async () => {
  await assert.rejects(build({}), /prerelease\.js needs `versions`/)
  await assert.rejects(build({ versions: 'goal' }), /`versions` must be a list of names/)
})
