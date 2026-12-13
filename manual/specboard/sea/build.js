// build.js builds bin/specboard and what it loads into dist/, shaped as
// /opt/spec-board/ (`just specboard-dist`; metafore/books/architecture/specboard-skill.md):
//
//   bin/specboard                     main.js and the client, as a Node single executable application
//   lib/specboard/node_modules/       the server's packages (this folder's package-lock.json)
//   lib/books/node_modules/           the book build's packages: unified and the rest, and
//                                     mermaid-cli (manual/package-lock.json, without Antora's)
//   lib/bookbuild/                    a copy of manual/bookbuild/ (not its tests), with
//                                     node_modules linking to ../books/node_modules
//
// It runs in this folder after `npm ci` (esbuild and postject), and ends
// by running `bin/specboard --version`.
import { execFileSync } from 'node:child_process'
import { chmodSync, copyFileSync, cpSync, mkdirSync, readFileSync, rmSync, symlinkSync, writeFileSync } from 'node:fs'
import { join, relative, resolve, sep } from 'node:path'
import { fileURLToPath } from 'node:url'
import { build } from 'esbuild'
import { inject } from 'postject'

// The Node bin/specboard is built with, and so runs on. On Node 22 the
// executable's main can import() a file on disk (main.js's .js dispatch,
// which mmdc needs); later Nodes' docs say it throws. A new major needs
// that, and test/dist.test.js, checked again.
const NODE_MAJOR = 22

// The AsciiDoc books' packages in manual/package.json, which lib/books/
// leaves out.
const ASCIIDOC = ['antora', '@antora/lunr-extension', '@asciidoctor/core', 'downdoc']

const here = resolve(fileURLToPath(import.meta.url), '..', '..')
const repo = resolve(here, '..', '..')
const dist = join(here, 'dist')
const lib = join(dist, 'lib')

if (Number(process.versions.node.split('.')[0]) !== NODE_MAJOR) {
  console.error(`specboard-dist: bin/specboard is built with Node ${NODE_MAJOR}, not ${process.version}`)
  process.exit(1)
}

rmSync(dist, { recursive: true, force: true })
mkdirSync(join(dist, 'bin'), { recursive: true })

// The two package trees, each `npm ci` from its own lockfile, because the
// two pin different versions of some packages. The server needs only its
// dependencies; the books' packages are all devDependencies.
const install = (from, to, args, env = {}) => {
  mkdirSync(to, { recursive: true })
  for (const f of ['package.json', 'package-lock.json']) copyFileSync(join(from, f), join(to, f))
  execFileSync('npm', ['ci', '--no-audit', '--no-fund', '--loglevel=error', ...args], { cwd: to, stdio: 'inherit', env: { ...process.env, ...env } })
}
install(here, join(lib, 'specboard'), ['--omit=dev'])
// mmdc runs the studio's headless Chrome: puppeteer downloads none
// (manual/.puppeteerrc.cjs, which is not in lib/books/).
install(join(repo, 'manual'), join(lib, 'books'), [], { PUPPETEER_SKIP_DOWNLOAD: 'true' })
// manual/'s lockfile still pins the AsciiDoc books' packages, which the book
// build doesn't load: uninstalling them from the copy keeps every other
// package at the version the lockfile pins.
execFileSync('npm', ['uninstall', '--no-audit', '--no-fund', '--loglevel=error', ...ASCIIDOC], { cwd: join(lib, 'books'), stdio: 'inherit', env: { ...process.env, PUPPETEER_SKIP_DOWNLOAD: 'true' } })
// npm leaves their scopes' folders, empty.
for (const scope of new Set(ASCIIDOC.filter((p) => p.startsWith('@')).map((p) => p.split('/')[0]))) {
  rmSync(join(lib, 'books', 'node_modules', scope), { recursive: true, force: true })
}
// The book build finds its packages, and mmdc, in the books' tree: a link,
// relative, so it holds wherever dist/ is copied to.
const bookbuild = join(repo, 'manual', 'bookbuild')
cpSync(bookbuild, join(lib, 'bookbuild'), { recursive: true, filter: (f) => !['test', 'node_modules'].includes(relative(bookbuild, f).split(sep)[0]) })
symlinkSync(join('..', 'books', 'node_modules'), join(lib, 'bookbuild', 'node_modules'))

// The bundles. Packages stay out: the executable's require is one from
// lib/specboard/app/src/, which finds them in lib/specboard/node_modules/.
// Each module's import.meta.url is a file there too, so the paths src/
// takes from it land where they do in the repository, and
// createRequire(import.meta.url) finds the server's packages.
const banner = `const __specboardFile = require('node:path').join(require('node:path').dirname(process.execPath), '..', 'lib', 'specboard', 'app', 'src', 'specboard.js')
require = require('node:module').createRequire(__specboardFile)
const __specboardURL = require('node:url').pathToFileURL(__specboardFile).href`
const server = { bundle: true, platform: 'node', format: 'cjs', target: 'node22', packages: 'external', write: false, logLevel: 'error', banner: { js: banner }, define: { 'import.meta.url': '__specboardURL' } }
const text = async (opts) => (await build(opts)).outputFiles[0].text
const tmp = join(dist, 'sea')
mkdirSync(tmp)
const assets = {
  // As server.js's bundleClient bundles it from source.
  'app.js': await text({ entryPoints: [join(here, 'client', 'app.js')], bundle: true, format: 'esm', minify: true, write: false, logLevel: 'error' }),
  'diagram-worker.js': await text({ ...server, entryPoints: [join(here, 'src', 'diagram-worker.js')] }),
  'check-worker.js': await text({ ...server, entryPoints: [join(here, 'src', 'check-worker.js')] }),
}
for (const [name, data] of Object.entries(assets)) writeFileSync(join(tmp, name), data)
writeFileSync(join(tmp, 'main.js'), await text({ ...server, entryPoints: [join(here, 'sea', 'main.js')] }))
writeFileSync(join(tmp, 'sea-config.json'), JSON.stringify({
  main: join(tmp, 'main.js'),
  output: join(tmp, 'sea.blob'),
  disableExperimentalSEAWarning: true,
  assets: {
    ...Object.fromEntries(Object.keys(assets).map((name) => [name, join(tmp, name)])),
    ...Object.fromEntries(['index.html', 'style.css', 'preview.html'].map((name) => [name, join(here, 'client', name)])),
  },
}))
execFileSync(process.execPath, ['--experimental-sea-config', join(tmp, 'sea-config.json')], { stdio: 'inherit' })

const exe = join(dist, 'bin', 'specboard')
copyFileSync(process.execPath, exe)
chmodSync(exe, 0o755)
await inject(exe, 'NODE_SEA_BLOB', readFileSync(join(tmp, 'sea.blob')), { sentinelFuse: 'NODE_SEA_FUSE_fce680ab2cc467b6e072b8b5df1996b2' })
rmSync(tmp, { recursive: true })

execFileSync(exe, ['--version'], { stdio: 'inherit' })
