// diagrams.js: renders each ```mermaid alt="…"``` fence to an SVG image file
// (manual-diagrams.md), as standards/extensions/diagrams.js does for
// AsciiDoc. A strict CSP (the Jam app's, for the manual it embeds) blocks
// inline styles, and Mermaid styles its SVG with one, so the SVG is an image
// file, `_diagrams/<hash>.svg` beside the page, never inline. The plugin adds
// it to the catalog's files and to file.data.files, so the site publishes it
// as any image. `alt` is required: it is the image's alt text and the SVG's
// <title>. internal.js has already dropped a diagram in `:::internal` from the
// customer build.
//
// mmdc (@mermaid-js/mermaid-cli, pinned in manual/package.json) runs with
// $JAM_BROWSER, else the kit's /opt/chrome-headless-shell (callers set
// JAM_BROWSER from scripts/manual-browser.sh). Renders are cached in
// manual/build/diagrams/, keyed by the source and mmdc's version. A fence
// without alt, one whose alt holds its own quote (`alt="Say \"hi\""`, which
// would end at the second quote: put a `"` inside `alt='…'` instead), or one
// mmdc fails to render in time, is an error on the fence's line.
//
// options.diagrams:
//   missing_browser: 'error' (default) or 'note': with no headless Chrome,
//     every diagram shows its source with the note "Diagram not drawn: no
//     headless Chrome", and the build (each options.diagrams object: site.js
//     gives each site() its own) reports one warning
//   cache_dir: the cache (default manual/build/diagrams)
//   mmdc: another mmdc's cli.js (the tests' stub)
//   kit_browser: another kit Chrome (the tests' missing one)
//   timeout_ms: how long mmdc may take to render a diagram (default 120000)
import { execFile } from 'node:child_process'
import crypto from 'node:crypto'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { promisify } from 'node:util'
import { error, walk, warning } from '../lib/tree.js'

const run = promisify(execFile)
const KIT_BROWSER = '/opt/chrome-headless-shell/chrome-headless-shell'
const CACHE_DIR = fileURLToPath(new URL('../../build/diagrams/', import.meta.url))
const MMDC = path.join('@mermaid-js', 'mermaid-cli', 'src', 'cli.js')
const MISSING_BROWSER = ['error', 'note']
const NOT_DRAWN = 'Diagram not drawn: no headless Chrome'
const TIMEOUT_MS = 120000

// The options.diagrams objects whose build has reported its missing Chrome.
const warned = new WeakSet()
// mmdc's version, by its cli.js.
const versions = new Map()

export default function diagrams ({ catalog, path: page, diagrams: options = {} }) {
  const missingBrowser = options.missing_browser ?? 'error'
  if (!MISSING_BROWSER.includes(missingBrowser)) {
    throw new Error(`diagrams.js: missing_browser is ${missingBrowser}, not one of ${MISSING_BROWSER.join(', ')}`)
  }
  return async (tree, file) => {
    const fences = []
    walk(tree, (node, _, parent) => {
      if (node.type === 'code' && node.lang === 'mermaid') fences.push({ node, parent })
    })
    if (fences.length === 0) return
    const chrome = browser(options.kit_browser ?? KIT_BROWSER)
    for (const { node, parent } of fences) {
      const replace = (...nodes) => parent.children.splice(parent.children.indexOf(node), 1, ...nodes)
      const alt = altOf(node.meta)
      if (alt === CUT) {
        error(file, node, 'a mermaid fence\'s alt can\'t hold its own quote: put a " inside alt=\'…\', or a \' inside alt="…"')
        continue
      }
      if (!alt) {
        error(file, node, 'a mermaid fence needs alt="…", the image\'s alt text and the SVG\'s title')
        continue
      }
      if (!chrome && missingBrowser === 'note') {
        if (!warned.has(options)) warning(file, node, 'no headless Chrome: diagrams not drawn or checked')
        warned.add(options)
        replace(notDrawn(node), { ...node, meta: null })
        continue
      }
      let svg
      try {
        svg = withTitle(await draw(node.value + '\n', chrome, options), alt)
      } catch (e) {
        error(file, node, e.message)
        continue
      }
      const name = `_diagrams/${sha256(svg).slice(0, 20)}.svg`
      const target = path.posix.join(path.posix.dirname(page), name)
      if (!catalog.files.has(target)) catalog.files.set(target, { read: () => Buffer.from(svg) })
      file.data.files.add(target)
      replace({ type: 'paragraph', position: node.position, children: [{ type: 'image', url: name, alt, position: node.position }] })
    }
  }
}

// altOf returns the alt="…" (or alt='…') in a fence's meta, or CUT when a
// quote of its own ends it early (Markdown has already read `\"` as `"`):
// the rest of the meta, without the quoted attributes after it, still holds
// that quote.
const CUT = Symbol('cut')
function altOf (meta) {
  const m = (meta ?? '').match(/(?:^|\s)alt=(?:"([^"]*)"|'([^']*)')(.*)$/)
  const rest = m?.[3].replace(/(?:^|\s)[\w-]+=(?:"[^"]*"|'[^']*')(?=\s|$)/g, '')
  if (rest?.includes(m[1] === undefined ? "'" : '"')) return CUT
  return (m?.[1] ?? m?.[2] ?? '').trim()
}

// notDrawn is the note that stands in for a diagram no Chrome drew; the
// source follows it. blocks.js gives the note its <div class="note">.
function notDrawn (node) {
  return {
    type: 'containerDirective',
    name: 'note',
    attributes: {},
    position: node.position,
    children: [{ type: 'paragraph', children: [{ type: 'text', value: NOT_DRAWN }] }]
  }
}

// draw returns mmdc's SVG of source, from the cache when it has it. With no
// headless Chrome (chrome undefined), a diagram not in the cache throws.
async function draw (source, chrome, options) {
  const mmdc = options.mmdc ? path.resolve(options.mmdc) : findMmdc()
  if (!versions.has(mmdc)) {
    const version = run(process.execPath, [mmdc, '--version']).then((r) => r.stdout.trim())
    versions.set(mmdc, version)
    // A failure (mmdc mid-install, say) isn't kept: the next diagram tries again.
    version.catch(() => versions.delete(mmdc))
  }
  const key = sha256(`${await versions.get(mmdc)}\0${source}`)
  const cacheDir = path.resolve(options.cache_dir ?? CACHE_DIR)
  const cached = path.join(cacheDir, `${key}.svg`)
  if (fs.existsSync(cached)) return fs.readFileSync(cached, 'utf8')
  if (!chrome) {
    throw new Error('no headless Chrome to render the diagram: set JAM_BROWSER="$(scripts/manual-browser.sh)" ' +
      `(no ${KIT_BROWSER})`)
  }
  fs.mkdirSync(cacheDir, { recursive: true })
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'bookbuild-diagram-'))
  const input = path.join(tmp, 'in.mmd')
  const output = path.join(tmp, 'out.svg')
  const config = path.join(tmp, 'puppeteer.json')
  fs.writeFileSync(input, source)
  fs.writeFileSync(config, JSON.stringify({ executablePath: chrome, headless: 'shell', args: ['--no-sandbox'] }))
  const timeout = options.timeout_ms ?? TIMEOUT_MS
  try {
    await run(process.execPath, [mmdc, '-q', '-i', input, '-o', output, '-p', config], { timeout })
    // Another build may have written it meanwhile: the rename replaces it
    // whole.
    fs.copyFileSync(output, `${cached}.${process.pid}`)
    fs.renameSync(`${cached}.${process.pid}`, cached)
  } catch (e) {
    if (e.killed) throw new Error(`mmdc took longer than ${timeout / 1000}s to render the diagram`)
    throw new Error(`mmdc failed to render the diagram:\n${(e.stderr?.toString() || e.message).trim()}`)
  } finally {
    fs.rmSync(tmp, { recursive: true, force: true })
  }
  return fs.readFileSync(cached, 'utf8')
}

// findMmdc returns the path of mmdc's cli.js in the first node_modules that
// has it, looking up from this file and the current directory. (Its package
// exports hide cli.js from import.meta.resolve.)
function findMmdc () {
  for (const start of [path.dirname(fileURLToPath(import.meta.url)), process.cwd()]) {
    for (let dir = start; ; dir = path.dirname(dir)) {
      const cli = path.join(dir, 'node_modules', MMDC)
      if (fs.existsSync(cli)) return cli
      if (path.dirname(dir) === dir) break
    }
  }
  throw new Error(`no mmdc to render the diagram: run npm ci in manual/ (no node_modules/${MMDC})`)
}

// browser returns the headless Chrome mmdc runs, $JAM_BROWSER, else the
// kit's; undefined with neither.
function browser (kitBrowser) {
  if (process.env.JAM_BROWSER) return process.env.JAM_BROWSER
  if (fs.existsSync(kitBrowser)) return kitBrowser
}

// withTitle gives mmdc's svg alt as its <title>, and its size from its viewBox
// in place of width="100%" (an <img> of that has no natural size).
function withTitle (svg, alt) {
  const open = svg.match(/^\s*<svg\b[^>]*>/)
  if (!open) throw new Error('mmdc wrote no SVG')
  let tag = open[0].trim()
  const box = tag.match(/\sviewBox="\s*[-\d.]+[\s,]+[-\d.]+[\s,]+([\d.]+)[\s,]+([\d.]+)\s*"/)
  if (box) {
    tag = tag.replace(/\s(?:width|height)="[^"]*"/g, '').replace(/^<svg/, `<svg width="${box[1]}" height="${box[2]}"`)
  }
  return `${tag}<title>${escapeXml(alt)}</title>${svg.slice(open[0].length)}`
}

function escapeXml (text) {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
}

function sha256 (text) {
  return crypto.createHash('sha256').update(text).digest('hex')
}
