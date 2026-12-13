// The spec whiteboard's commands, for both of its entries: bin/specboard.js
// (`just specboard`, from source) and sea/main.js (bin/specboard, the
// executable `just specboard-dist` builds).
//
//   specboard serve [--port 4410] [--session <name>]  serve every open request
//   specboard new <id> --title <title> --changelog <line>  start a request
//   specboard open <id>                        open a request, from main or its branch
//   specboard tidy <id> [--done | --abort]     pause checkpoints to squash; push the result
//   specboard build [[--ref <ref>] [--against <ref>] [--book <dir>]... | --requests <id> [--cache <dir>]] [--json]
//                                              the book build of the books, or with a request applied, for Check
//   specboard site [--customer] --out <dir>    the books' site from release and main
//   specboard --version                        its version, unified's and mermaid-cli's
//
// --root names the repository (default: the entry's root).
import { existsSync, readFileSync, readdirSync, rmSync, statSync } from 'node:fs'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { parseArgs } from 'node:util'
import { Catalog } from '../src/catalog.js'
import { placer } from '../src/check.js'
import * as checkpoints from '../src/checkpoints.js'
import * as config from '../src/config.js'
import { git, ok } from '../src/git.js'
import { LEFT } from '../src/preview.js'
import * as requests from '../src/requests.js'
import { createApp } from '../src/server.js'

function fail (msg) {
  console.error(msg)
  process.exit(2)
}

// booksIn is the books in the working tree at root: the folders under
// metafore/books/ with a book.yml, by their paths in the repository.
function booksIn (root) {
  const dir = join(root, config.BOOKS)
  if (!existsSync(dir)) return []
  return readdirSync(dir, { withFileTypes: true }).filter((e) => e.isDirectory() && existsSync(join(dir, e.name, 'book.yml'))).map((e) => `${config.BOOKS}/${e.name}`).sort()
}

// booksAt is the books on a ref of the repository at root.
async function booksAt (root, ref) {
  const out = await git(root, 'ls-tree', '--name-only', `${ref}:${config.BOOKS}`).catch(() => '')
  const books = []
  for (const name of out.split('\n').filter(Boolean)) {
    if (await ok(root, 'cat-file', '-e', `${ref}:${config.BOOKS}/${name}/book.yml`)) books.push(`${config.BOOKS}/${name}`)
  }
  return books
}

// run runs the command in argv. name is the command's name in its usage;
// root is the default --root; books is the folder whose
// node_modules holds the books' build packages (unified and the rest, and
// mermaid-cli); bookbuild is the book build's folder (manual/bookbuild/);
// version is the whiteboard's; app holds more of createApp's options.
export async function run (argv, { name, root: defaultRoot, books, bookbuild, version, app: appOptions = {} }) {
  const usage = `usage: ${name} serve [--port 4410] [--session <name>]
       ${name} new <id> --title <title> --changelog <line>
       ${name} open <id>
       ${name} tidy <id> [--done | --abort]
       ${name} build [[--ref <ref>] [--against <ref>] [--book <dir>]... | --requests <id> [--cache <dir>]] [--json]
       ${name} site [--customer] --out <dir>
       ${name} --version`

  const installed = () => {
    if (!existsSync(join(books, 'node_modules'))) fail(`specboard: no ${join(books, 'node_modules')}: the books' build is not installed`)
  }
  if (argv[0] === 'build') {
    installed()
    return markdownBuild(argv.slice(1), { usage, root: defaultRoot, bookbuild, mmdc: appOptions.mmdc })
  }
  if (argv[0] === 'site') {
    installed()
    return markdownSite(argv.slice(1), { usage, root: defaultRoot, bookbuild, mmdc: appOptions.mmdc })
  }
  let values, positionals
  try {
    ({ values, positionals } = parseArgs({
      args: argv,
      allowPositionals: true,
      options: {
        port: { type: 'string', default: '4410' },
        title: { type: 'string' },
        changelog: { type: 'string' },
        session: { type: 'string', default: 'session' },
        done: { type: 'boolean' },
        abort: { type: 'boolean' },
        version: { type: 'boolean' },
        root: { type: 'string', default: defaultRoot },
      },
    }))
  } catch (err) {
    fail(`${err.message}\n${usage}`)
  }
  if (values.version) {
    installed()
    // mermaid-cli exports only its main module: its package.json is read by path.
    const pkg = (p) => JSON.parse(readFileSync(join(books, 'node_modules', p, 'package.json'), 'utf8')).version
    console.log(`specboard ${version}\nunified ${pkg('unified')}\n@mermaid-js/mermaid-cli ${pkg('@mermaid-js/mermaid-cli')}`)
    return
  }
  const root = resolve(values.root)
  const [cmd, ...args] = positionals

  try {
    switch (cmd) {
      case 'serve': {
        if (args.length) fail(usage)
        const port = Number(values.port)
        if (!Number.isInteger(port) || port < 0) fail(`--port ${values.port}: not a port`)
        if (!existsSync(join(root, config.BOOKS))) fail(`specboard: ${root} has no ${config.BOOKS}/: the whiteboard works on its books and requests (manual-specboard.md)`)
        await requests.reopenAll(root)
        const app = await createApp({ ...appOptions, root, session: values.session })
        // --port 0 takes any free port (the tests).
        const server = await app.listen(port)
        // Write what the editors typed in the last moments before stopping,
        // on Ctrl-C, a kill, or the terminal closing (SIGHUP). A signal can
        // come twice (bin/specboard passes on one sent to its process group,
        // which got it too): the repeat waits for the first.
        let stopping = false
        for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) {
          process.on(sig, () => {
            if (stopping) return
            stopping = true
            server.close()
            app.cosync.close().finally(() => process.exit(0))
          })
        }
        console.log(`specboard: serving ${(await requests.list(root)).length} open requests on http://127.0.0.1:${server.address().port}/`)
        break
      }
      case 'new': {
        if (args.length !== 1 || !values.title || !values.changelog) fail(usage)
        const r = await requests.create(root, { id: args[0], title: values.title, changelog: values.changelog })
        console.log(`specboard: started ${r.id} on ${r.branch} in ${requests.worktree(root, r.id)}`)
        break
      }
      case 'open': {
        if (args.length !== 1) fail(usage)
        const r = await requests.open(root, args[0])
        console.log(`specboard: opened ${r.id} on ${r.branch} in ${requests.worktree(root, r.id)}`)
        break
      }
      case 'tidy': {
        if (args.length !== 1 || (values.done && values.abort)) fail(usage)
        const id = encodeURIComponent(args[0])
        if (values.done) {
          const out = await checkpoints.call(root, `/api/requests/${id}/tidy/done`)
          console.log(`specboard: pushed ${args[0]} at ${out.head.slice(0, 7)}; checkpoints resume`)
        } else if (values.abort) {
          const out = await checkpoints.call(root, `/api/requests/${id}/tidy/abort`)
          console.log(`specboard: ${args[0]} is back at ${out.head.slice(0, 7)}; checkpoints resume`)
        } else {
          const out = await checkpoints.call(root, `/api/requests/${id}/tidy`)
          console.log(`specboard: committed what was pending; checkpoints of ${args[0]} are paused.
Squash its commits with git reset --soft and git commit only (a checkout shows in the open editors),
changing no text and keeping who edited:
  cd ${quote(out.worktree)} && git reset --soft ${out.base.slice(0, 12)} && git commit -m '<title>'${out.editedBy.map((n) => ` --trailer ${quote(`Edited-by: ${n}`)}`).join('')}
then run: ${name} tidy ${args[0]} --done   (or --abort to put back ${out.head.slice(0, 7)})`)
        }
        break
      }
      default:
        fail(usage)
    }
  } catch (err) {
    console.error(`specboard: ${err.message}`)
    process.exit(2)
  }
}

// diagramsOf is the book build's diagrams option for root: the cache Check
// and the preview use, and mmdc (bin/specboard's, or the one the book build
// finds in its node_modules).
const diagramsOf = (root, mmdc, more = {}) => ({ cache_dir: join(root, 'manual', 'build', 'diagrams'), ...(mmdc && { mmdc }), ...more })

// markdownBuild is `build`: the book build of root's books (the folders
// under metafore/books/ with a book.yml, or each --book) at --ref (default:
// the working tree), every page rendered as the team site renders it, with
// no headless Chrome a note. With --against, each book is compared with its
// pages at that ref, a difference with no mark an error (book-build.md). It prints each message,
// with its file's path in the repository, as `level: file:line: message`, or
// with --json one JSON object per line, {level, file, line, message}; it
// exits 1 when one is an error.
async function markdownBuild (argv, { usage, root: defaultRoot, bookbuild, mmdc }) {
  let values
  try {
    ({ values } = parseArgs({
      args: argv,
      options: {
        root: { type: 'string', default: defaultRoot },
        ref: { type: 'string' },
        against: { type: 'string' },
        book: { type: 'string', multiple: true },
        requests: { type: 'string' },
        cache: { type: 'string' },
        json: { type: 'boolean' },
      },
    }))
  } catch (err) {
    fail(`${err.message}\n${usage}`)
  }
  const root = resolve(values.root)
  const { ref, against } = values
  if (values.requests !== undefined) {
    if (!/^[A-Za-z0-9_-]+$/.test(values.requests)) fail(`--requests ${values.requests}: a request id, such as COV-700`)
    if (ref || against || values.book) fail(`--requests takes no --ref, --against or --book\n${usage}`)
    return requestBuild(root, values.requests, { bookbuild, json: values.json, diagrams: diagramsOf(root, mmdc, { missing_browser: 'note', ...(values.cache && { cache_dir: resolve(values.cache) }) }) })
  }
  try {
    const dirs = (values.book ?? (ref ? await booksAt(root, ref) : booksIn(root))).map((d) => d.replace(/\/+$/, ''))
    const { catalog, render, compareBook } = await import(pathToFileURL(join(bookbuild, 'index.js')).href)
    const has = (at, file) => at ? ok(root, 'cat-file', '-e', `${at}:${file}`) : existsSync(join(root, file))
    const diagrams = diagramsOf(root, mmdc, { missing_browser: 'note' })
    const messages = []
    let built = 0
    for (const dir of dirs) {
      if (!await has(ref, `${dir}/book.yml`)) continue
      built++
      const inRepo = (m) => ({ level: m.level, file: m.file ? `${dir}/${m.file}` : dir, line: m.line ?? 1, message: m.message })
      const goal = catalog(join(root, dir), { ref })
      messages.push(...goal.messages.map(inRepo))
      let base = null
      let book = null
      if (against && await has(against, `${dir}/book.yml`)) {
        base = catalog(join(root, dir), { ref: against })
        book = compareBook(goal, base)
        messages.push(...book.messages.map(inRepo))
      } else if (against) {
        messages.push({ level: 'error', file: `${dir}/book.yml`, line: 1, message: `the book is not on ${against}: nothing to compare it with` })
      }
      for (const p of goal.pages.keys()) {
        const r = await render(goal, p, { build: 'team', diagrams, ...(base && { compare: { text: base.pages.get(p)?.text ?? null, book } }) })
        messages.push(...r.messages.map(inRepo))
      }
    }
    if (!built) fail(`specboard: no book (a folder with a book.yml) ${dirs.length ? `among ${dirs.join(', ')}` : `in ${config.BOOKS}/`}${ref ? ` on ${ref}` : ''}`)
    for (const m of messages) console.log(values.json ? JSON.stringify(m) : `${m.level}: ${m.file}:${m.line}: ${m.message}`)
    process.exitCode = messages.some((m) => m.level === 'error') ? 1 : 0
  } catch (err) {
    fail(`specboard: ${err.message}`)
  }
}

// requestBuild is `build --requests <id>`: the book build of root's books
// with request id and the requests in its after applied, as `just manual
// --requests <id>` builds them: every page rendered, its changes marked,
// as the team site renders it (Catalog, src/catalog.js). Each message is
// at its place (placer, src/check.js): a line of a slot's text at the
// slot's line in its request.yml, with page, req, slot and slotLine, any
// other at the page's own line. A request left out is a warning. It prints
// the messages as markdownBuild does and exits 1 when one is an error.
async function requestBuild (root, id, { bookbuild, json, diagrams }) {
  // A request the tooling doesn't know is a bad command line: said before
  // the books load, which takes a while.
  if (!statSync(join(root, config.REQUESTS, id), { throwIfNoEntry: false })?.isDirectory()) fail(`specboard: no request ${id} in ${join(root, config.REQUESTS)}`)
  const tmp = join(requests.stateDir(root), 'tmp', 'build')
  let c = null
  // fail exits at once: the books written applied go first.
  const clean = () => { for (const d of c?.dirs ?? []) rmSync(d, { recursive: true, force: true }) }
  try {
    const load = async (p) => import(pathToFileURL(join(bookbuild, ...p.split('/'))).href)
    const [{ catalog, render }, { overlay }, { requestYml }] = await Promise.all([load('index.js'), load('requests/overlay.js'), load('requests/check.js')])
    // The pages render marked as the site marks them; places, with each
    // change's old text too, say where their lines come from.
    const marked = overlay(root, [id])
    const o = overlay(root, [id], { places: true })
    c = new Catalog(root, id, { tmp, load: async () => ({ catalog, overlay: () => ({ ...marked, places: new Map() }) }), log: () => {} })
    await c.load()
    if (c.unavailable || c.unapplied) throw new Error(c.unavailable ?? c.unapplied)
    const yml = new Map()
    const place = placer(o, {
      source: (file) => { try { return readFileSync(join(root, file), 'utf8') } catch { return null } },
      yml: (req) => yml.get(req) ?? yml.set(req, requestYml(root, req)).get(req),
    })
    const messages = []
    if (c.left) messages.push({ level: 'warning', file: requests.ymlOf(id), line: 1, message: `left out of the requests applied: ${(LEFT[c.left.reason] ?? (() => c.left.reason))(c.left.with)}` })
    for (const [book, entry] of c.books) {
      if (entry.error) {
        messages.push({ level: 'error', file: `${config.BOOKS}/${book}/book.yml`, line: 1, message: entry.error })
        continue
      }
      // A message on a file the requests applied have text for goes to its
      // place: the catalog's are at lines of the applied text, render's at
      // lines of the page's marked text.
      const at = (m, applied) => {
        const page = `${book}/${m.file}`
        const where = m.file && o.marked.has(page) ? place(page, m.line ?? 1, (applied ? marked.pages : marked.marked).get(page), { message: m.message }) : { file: m.file ? `${config.BOOKS}/${page}` : `${config.BOOKS}/${book}`, line: m.line ?? 1 }
        return { level: m.level, ...where, message: m.message }
      }
      messages.push(...entry.catalog.messages.map((m) => at(m, true)))
      for (const p of entry.catalog.pages.keys()) {
        const r = await render(entry.catalog, p, { build: 'team', diagrams, overlay: { titles: c.titles } })
        messages.push(...r.messages.map((m) => at(m, m.file !== p)))
      }
    }
    for (const m of messages) console.log(json ? JSON.stringify(m) : `${m.level}: ${m.file}:${m.line}: ${m.message}`)
    process.exitCode = messages.some((m) => m.level === 'error') ? 1 : 0
    clean()
  } catch (err) {
    clean()
    fail(`specboard: ${err.message}`)
  }
}

// The versions a site has, by the config's branch that is each.
const VERSIONS = [['release', 'released'], ['main', 'next']]

// markdownSite is `site`: the book build's site (manual/bookbuild/site.js)
// of root's books (the folders under metafore/books/ with a book.yml on one
// of the branches) into --out: the team site from the release and main
// branches as Released and Next, or with --customer, the customer site from
// release. Each branch is the working tree when it is checked out, else
// the local branch, else origin's; one that is none is skipped. It prints
// the build's messages and exits 1 when one is an error.
async function markdownSite (argv, { usage, root: defaultRoot, bookbuild, mmdc }) {
  let values
  try {
    ({ values } = parseArgs({
      args: argv,
      options: {
        root: { type: 'string', default: defaultRoot },
        out: { type: 'string' },
        customer: { type: 'boolean' },
      },
    }))
  } catch (err) {
    fail(`${err.message}\n${usage}`)
  }
  if (!values.out) fail(usage)
  const root = resolve(values.root)
  try {
    const cfg = await config.load(root)
    const current = await git(root, 'branch', '--show-current').catch(() => '')
    const branches = []
    for (const [key, version] of values.customer ? VERSIONS.slice(0, 1) : VERSIONS) {
      const name = cfg[key]
      if (name === current) branches.push({ version })
      else if (await ok(root, 'rev-parse', '--verify', '--quiet', `refs/heads/${name}`)) branches.push({ ref: `refs/heads/${name}`, version })
      else if (await ok(root, 'rev-parse', '--verify', '--quiet', `refs/remotes/origin/${name}`)) branches.push({ ref: `refs/remotes/origin/${name}`, version })
      else console.warn(`specboard: no branch ${name}, nor origin/${name}: the site has no ${version} version`)
    }
    if (!branches.length) fail('specboard: none of the branches is there: no site')
    const markdown = async (dir) => {
      for (const { ref } of branches) {
        if (ref ? await ok(root, 'cat-file', '-e', `${ref}:${dir}/book.yml`) : existsSync(join(root, dir, 'book.yml'))) return true
      }
      return false
    }
    const candidates = new Set(booksIn(root))
    for (const { ref } of branches) if (ref) for (const b of await booksAt(root, ref)) candidates.add(b)
    const dirs = []
    for (const dir of [...candidates].sort()) if (await markdown(dir)) dirs.push(dir)
    if (!dirs.length) fail(`specboard: no book (a folder with a book.yml) in ${config.BOOKS}/`)
    const { site } = await import(pathToFileURL(join(bookbuild, 'site.js')).href)
    const build = values.customer ? 'customer' : 'team'
    const out = resolve(values.out)
    const r = await site({ books: dirs.map((dir) => ({ dir: join(root, dir), branches })), build, out, diagrams: diagramsOf(root, mmdc) })
    for (const m of r.messages) console.log(`${m.level}: ${[m.book, m.version].filter(Boolean).join('/')}${m.book || m.version ? ': ' : ''}${m.file}:${m.line}: ${m.message}`)
    console.log(`specboard: ${r.errors ? 'failed to write' : 'wrote'} the ${build} site of ${dirs.join(', ')} (${branches.map((b) => b.version).join(', ')}) to ${out}${r.errors ? `: ${r.errors} errors` : ''}`)
    process.exitCode = r.errors ? 1 : 0
  } catch (err) {
    fail(`specboard: ${err.message}`)
  }
}

// quote makes s one word for a POSIX shell.
function quote (s) {
  return `'${s.replaceAll("'", "'\\''")}'`
}
