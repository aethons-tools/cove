// Antora extension: Mermaid diagrams as SVG image files (standards/README.md, "Diagrams").
//
// Each `[mermaid,alt="…"]` listing block becomes an image block (keeping the
// block's id, role and title) that shows an SVG file rendered by mmdc
// (@mermaid-js/mermaid-cli, pinned in the book repo's package.json). A strict
// CSP (the Jam app's, for the manual it embeds) blocks inline styles, and
// Mermaid styles its SVG with one, so the SVG is an image file, never inline. `alt` is required: it is the image's alt
// text and the SVG's <title>. The file is added to the page's module as
// `_diagrams/<hash>.svg`; in the customer build internal.js drops it, as any
// image, when no published page shows it (an internal page or block).
//
// mmdc runs with $JAM_BROWSER, else the kit's /opt/chrome-headless-shell
// (standards/scripts/browser.sh provides one elsewhere). mmdc is the book
// repo's: found in a node_modules above the playbook, the antora command
// (require.main), the current directory or here. Renders are cached in
// `cache_dir` (default build/diagrams, relative to the playbook), keyed by the
// source and mmdc's version. A block without alt, or one mmdc fails to
// render, fails the build with its page and line.
//
// With no headless Chrome, a diagram not in the cache fails the build too,
// unless `missing_browser: note`: then a $JAM_BROWSER that does not exist
// counts as none (mmdc runs the kit's Chrome, if any), and with no headless
// Chrome every diagram shows its source with the note "Diagram not drawn: no
// headless Chrome" (alt is still required), and the build logs one warning
// through Antora's logger.
//
// Playbook (every one, the customer one included):
//   antora:
//     extensions:
//     - require: ./standards/extensions/diagrams.js   # relative to the playbook
//       cache_dir: build/diagrams   # optional
//       missing_browser: error      # optional; or note: show sources, don't fail
//       mmdc: <path>                # optional, another mmdc (the tests' fake)
//       kit_browser: <path>         # optional, another kit Chrome (the tests' missing one)
'use strict'

const { execFileSync } = require('node:child_process')
const crypto = require('node:crypto')
const fs = require('node:fs')
const os = require('node:os')
const path = require('node:path')

const KIT_BROWSER = '/opt/chrome-headless-shell/chrome-headless-shell'
const MISSING_BROWSER = ['error', 'note']
const NOT_DRAWN = 'Diagram not drawn: no headless Chrome'
const MMDC = path.join('@mermaid-js', 'mermaid-cli', 'src', 'cli.js')

function register ({ config, playbook }) {
  const cacheDir = path.resolve(playbook.dir, config.cacheDir ?? 'build/diagrams')
  let mmdc = config.mmdc && path.resolve(playbook.dir, config.mmdc)
  const env = playbook.env ?? process.env
  const kitBrowser = config.kitBrowser ? path.resolve(playbook.dir, config.kitBrowser) : KIT_BROWSER
  const missingBrowser = config.missingBrowser ?? 'error'
  if (!MISSING_BROWSER.includes(missingBrowser)) {
    throw new Error(`diagrams.js: missing_browser is ${missingBrowser}, not one of ${MISSING_BROWSER.join(', ')}`)
  }
  const logger = this.getLogger('diagrams')
  let chrome // the headless Chrome mmdc runs; with missing_browser: note, false for none
  let warned = false
  let version
  let puppeteerConfig

  // render returns mmdc's SVG of source, from the cache when it has it.
  function render (source) {
    mmdc ??= findMmdc(playbook.dir)
    version ??= execFileSync(process.execPath, [mmdc, '--version']).toString().trim()
    const key = sha256(`${version}\0${source}`)
    const cached = path.join(cacheDir, `${key}.svg`)
    if (fs.existsSync(cached)) return fs.readFileSync(cached, 'utf8')
    puppeteerConfig ??= writePuppeteerConfig((chrome ??= browser(env, kitBrowser)))
    fs.mkdirSync(cacheDir, { recursive: true })
    const input = path.join(cacheDir, `${key}.${process.pid}.mmd`)
    const output = path.join(cacheDir, `${key}.${process.pid}.tmp.svg`)
    fs.writeFileSync(input, source)
    try {
      execFileSync(process.execPath, [mmdc, '-q', '-i', input, '-o', output, '-p', puppeteerConfig], {
        stdio: ['ignore', 'pipe', 'pipe'],
      })
    } catch (err) {
      const why = (err.stderr?.toString() || err.message).trim()
      throw new Error(`mmdc failed to render the diagram:\n${why}`)
    } finally {
      fs.rmSync(input, { force: true })
    }
    fs.renameSync(output, cached)
    return fs.readFileSync(cached, 'utf8')
  }

  this.once('beforeProcess', ({ siteAsciiDocConfig }) => {
    siteAsciiDocConfig.extensions ??= []
    siteAsciiDocConfig.extensions.push({
      register (registry, { file, contentCatalog }) {
        registry.block('mermaid', function () {
          this.onContext('listing')
          this.parseContentAs('raw')
          this.process((parent, reader, attrs) => {
            const fail = (msg) => {
              throw new Error(`${pageName(file)}, line ${blockLine(parent)}: ${msg}`)
            }
            const { alt } = attrs
            if (!alt) fail('a mermaid block needs alt="…", the image\'s alt text and the SVG\'s title')
            if (missingBrowser === 'note') {
              chrome ??= browser(env, kitBrowser, false) || false
              if (!chrome) return notDrawn(this, parent, reader.getLines(), attrs)
            }
            let svg
            try {
              svg = withTitle(render(reader.getLines().join('\n') + '\n'), alt)
            } catch (err) {
              fail(err.message)
            }
            const { component, version, module: module_ } = file.src
            const relative = `_diagrams/${sha256(svg).slice(0, 20)}.svg`
            const src = { component, version, module: module_, family: 'image', relative }
            if (!contentCatalog.getById(src)) {
              contentCatalog.addFile({ contents: Buffer.from(svg), src: { ...src, mediaType: 'image/svg+xml' } })
            }
            const image = { target: relative, alt }
            for (const name of ['id', 'role']) if (attrs[name]) image[name] = attrs[name]
            const block = this.createImageBlock(parent, image)
            // The parser titles only the blocks it builds itself.
            if (attrs.title) {
              block.setTitle(attrs.title)
              block.assignCaption(attrs.caption, 'figure')
            }
            return block
          })
        })
      },
    })
  })

  // notDrawn returns the block that stands in for a diagram with no headless
  // Chrome to draw it: the note and the source, with the block's id, role and
  // title. The first one logs the build's warning.
  function notDrawn (processor, parent, lines, attrs) {
    if (!warned) logger.warn('no headless Chrome: diagrams not drawn or checked')
    warned = true
    const block = processor.createBlock(parent, 'open', [], pick(attrs, 'id', 'role'))
    block.append(processor.createBlock(block, 'admonition', NOT_DRAWN, { name: 'note', textlabel: 'Note' }))
    block.append(processor.createBlock(block, 'listing', lines, {}, { subs: ['specialcharacters'] }))
    if (attrs.title) {
      // Numbered as a figure, as a drawn diagram is; an open block shows only
      // its title, so the caption ("Figure 1. ") goes into it. A reference
      // to it reads the title without the caption, as one to a drawn diagram.
      block.setTitle(attrs.title)
      block.assignCaption(attrs.caption, 'figure')
      const captioned = `${block.getCaption() ?? ''}${attrs.title}`
      const xreftext = block.$xreftext
      block.$xreftext = function (...args) {
        this.setTitle(attrs.title)
        try {
          return xreftext.apply(this, args)
        } finally {
          this.setTitle(captioned)
        }
      }
      block.setTitle(captioned)
    }
    return block
  }
}

function pick (attrs, ...names) {
  return Object.fromEntries(names.filter((name) => attrs[name]).map((name) => [name, attrs[name]]))
}

// findMmdc returns the path of mmdc's cli.js in the first node_modules that
// has it, looking up from the playbook's dir, the antora command's, the
// current directory and this file's. (Its package exports hide cli.js from
// require.resolve.)
function findMmdc (playbookDir) {
  const starts = [playbookDir, require.main?.filename && path.dirname(require.main.filename), process.cwd(), __dirname]
  for (const start of starts.filter(Boolean)) {
    for (let dir = path.resolve(start); ; dir = path.dirname(dir)) {
      const cli = path.join(dir, 'node_modules', MMDC)
      if (fs.existsSync(cli)) return cli
      if (path.dirname(dir) === dir) break
    }
  }
  throw new Error(`no mmdc to render diagrams: add @mermaid-js/mermaid-cli to the book repo's package.json (no node_modules/${MMDC})`)
}

// browser returns the headless Chrome mmdc runs: $JAM_BROWSER, else the
// kit's. With neither, it throws, or returns undefined when required is false
// (and then a $JAM_BROWSER that does not exist counts as none).
function browser (env, kitBrowser, required = true) {
  if (env.JAM_BROWSER && (required || fs.existsSync(env.JAM_BROWSER))) return env.JAM_BROWSER
  if (fs.existsSync(kitBrowser)) return kitBrowser
  if (!required) return undefined
  throw new Error(
    `no headless Chrome to render diagrams: set JAM_BROWSER, or run standards/scripts/browser.sh (no ${kitBrowser})`
  )
}

// writePuppeteerConfig writes the puppeteer config mmdc launches browser with
// to a temp file and returns its path.
function writePuppeteerConfig (browser) {
  const file = path.join(fs.mkdtempSync(path.join(os.tmpdir(), 'book-diagrams-')), 'puppeteer.json')
  fs.writeFileSync(file, JSON.stringify({ executablePath: browser, headless: 'shell', args: ['--no-sandbox'] }))
  return file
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

// blockLine returns the line of the page the block's opening delimiter is on
// (where the document's reader marked the block's start).
function blockLine (parent) {
  return parent.getDocument().getReader().$cursor_at_mark().getLineNumber()
}

function escapeXml (text) {
  return text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
}

function sha256 (text) {
  return crypto.createHash('sha256').update(text).digest('hex')
}

function pageName (file) {
  const { component, version, module: module_, relative } = file.src
  return `${version ? version + '@' : ''}${component}:${module_}:${relative}`
}

module.exports = { register }
