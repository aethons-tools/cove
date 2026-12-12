// The spec whiteboard's commands, for both of its entries: bin/specboard.js
// (`just specboard`, from source) and sea/main.js (bin/specboard, the
// executable `just specboard-dist` builds).
//
//   specboard --to <target> [--port 4410] [--session <name>]  serve every open topic
//   specboard new <topic> --title <title> [--change <id>] [--to <target>]  open a topic
//   specboard pending                          print what waits; exit 1 if nothing, 2 on error
//   specboard seen <topic> [<n>]               mark the topic's comments up to n seen
//   specboard reply <topic> <id> <text>        reply to a comment as the session
//   specboard resolve <topic> <id>             resolve a comment
//   specboard tidy <topic> [--done | --abort]  pause checkpoints to squash; push the result
//   specboard build [--ref <ref>] [--against <ref>] [--book <dir>]... [--json]
//                                              the book build of the Markdown books, for Check
//   specboard build <playbook> [<antora option>...]  an AsciiDoc book's build: Antora's generate
//   specboard site [--customer] --out <dir>    the Markdown books' site from release, main and goal
//   specboard --version                        its version, unified's, Antora's and mermaid-cli's
//
// --root names the repository (default: the entry's root).
import { existsSync, readFileSync } from 'node:fs'
import Module from 'node:module'
import { join, resolve } from 'node:path'
import { pathToFileURL } from 'node:url'
import { parseArgs } from 'node:util'
import * as checkpoints from '../src/checkpoints.js'
import * as comments from '../src/comments.js'
import * as config from '../src/config.js'
import { git, ok } from '../src/git.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'

// The book build's options that take a value.
const BUILD_OPTIONS = ['--root', '--ref', '--against', '--book']

function fail (msg) {
  console.error(msg)
  process.exit(2)
}

// run runs the command in argv. name is the command's name in its usage;
// root is the default --root; home is the folder it runs in, whose
// node_modules holds the server's packages; books is the folder whose
// node_modules holds the books' build packages (unified and the rest, Antora
// and mermaid-cli); bookbuild is the book build's folder (manual/bookbuild/);
// version is the whiteboard's; app holds more of createApp's options.
export async function run (argv, { name, root: defaultRoot, home, books, bookbuild, version, app: appOptions = {} }) {
  const usage = `usage: ${name} --to <target> [--port 4410] [--session <name>]
       ${name} new <topic> --title <title> [--change <id>] [--to <target>]
       ${name} pending
       ${name} seen <topic> [<n>]
       ${name} reply <topic> <id> <text>
       ${name} resolve <topic> <id>
       ${name} tidy <topic> [--done | --abort]
       ${name} build [--ref <ref>] [--against <ref>] [--book <dir>]... [--json]
       ${name} build <playbook> [<antora option>...]
       ${name} site [--customer] --out <dir>
       ${name} --version`

  const installed = () => {
    if (!existsSync(join(books, 'node_modules'))) fail(`specboard: no ${join(books, 'node_modules')}: the books' build is not installed`)
  }
  // build with a playbook (an argument that is a .yml file, wherever it is,
  // but not the value of one of the book build's options), an AsciiDoc
  // book's, takes Antora's options: they pass through unparsed. Without, it
  // is the book build's.
  if (argv[0] === 'build') {
    installed()
    const args = argv.slice(1)
    if (args.some((a, i) => !a.startsWith('-') && /\.ya?ml$/.test(a) && !BUILD_OPTIONS.includes(args[i - 1]))) return build(books, args)
    return markdownBuild(argv.slice(1), { usage, root: defaultRoot, bookbuild, mmdc: appOptions.mmdc })
  }
  if (argv[0] === 'site') {
    installed()
    return markdownSite(argv.slice(1), { usage, root: defaultRoot, bookbuild, mmdc: appOptions.mmdc })
  }
  const { values, positionals } = parseArgs({
    args: argv,
    allowPositionals: true,
    options: {
      to: { type: 'string' },
      port: { type: 'string', default: '4410' },
      title: { type: 'string' },
      change: { type: 'string' },
      session: { type: 'string', default: 'session' },
      done: { type: 'boolean' },
      abort: { type: 'boolean' },
      version: { type: 'boolean' },
      root: { type: 'string', default: defaultRoot },
    },
  })
  if (values.version) {
    installed()
    // mermaid-cli exports only its main module: its package.json is read by path.
    const pkg = (p) => JSON.parse(readFileSync(join(books, 'node_modules', p, 'package.json'), 'utf8')).version
    console.log(`specboard ${version}\nunified ${pkg('unified')}\nantora ${pkg('antora')}\n@mermaid-js/mermaid-cli ${pkg('@mermaid-js/mermaid-cli')}`)
    return
  }
  const root = resolve(values.root)
  // standards/extensions/internal-blocks.js finds @asciidoctor/core from the
  // current directory: run in home, so it finds the one the preview's
  // Antora loader uses, whatever directory the command started in.
  process.chdir(home)
  const [cmd, ...args] = positionals

  try {
    switch (cmd) {
      case undefined: {
        if (!values.to) fail(usage)
        const port = Number(values.port)
        if (!Number.isInteger(port) || port < 0) fail(`--port ${values.port}: not a port`)
        await topics.reopenAll(root)
        // Without origin the server still starts; comments come back later.
        for (const { topic } of await topics.list(root)) {
          await checkpoints.restore(root, topic).catch((err) => console.warn(`specboard: restoring ${topic}'s comments: ${err.message}`))
        }
        const app = await createApp({ ...appOptions, root, to: values.to, session: values.session })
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
        console.log(`specboard: serving ${(await topics.list(root)).length} open topics on http://127.0.0.1:${server.address().port}/ (posting to ${values.to})`)
        break
      }
      case 'new': {
        if (args.length !== 1 || !values.title) fail(usage)
        const t = await topics.open(root, { topic: args[0], title: values.title, change: values.change ?? null, to: values.to ?? null })
        if (t.reopened) await checkpoints.restore(root, t.topic)
        console.log(`specboard: ${t.reopened ? 'reopened' : 'opened'} ${t.topic} (change ${t.change}) on ${t.branch} in ${topics.worktree(root, t.topic)}`)
        break
      }
      case 'pending': {
        const lines = [...await comments.pending(root), ...await checkpoints.pending(root)]
        if (!lines.length) process.exit(1)
        console.log(lines.join('\n'))
        break
      }
      case 'seen': {
        if (args.length < 1 || args.length > 2 || (args[1] !== undefined && !/^\d+$/.test(args[1]))) fail(usage)
        const out = await comments.seen(root, args[0], args[1] === undefined ? undefined : Number(args[1]))
        console.log(`specboard: ${args[0]}'s comments up to ${out.n} are seen, at ${out.commit.slice(0, 12)}`)
        break
      }
      case 'reply': {
        if (args.length < 3) fail(usage)
        const [topic, id, ...words] = args
        await checkpoints.call(root, `/api/topics/${encodeURIComponent(topic)}/comments/${encodeURIComponent(id)}/replies`, { body: { text: words.join(' ') } })
        console.log(`specboard: replied to ${topic} ${id}`)
        break
      }
      case 'resolve': {
        if (args.length !== 2) fail(usage)
        await checkpoints.call(root, `/api/topics/${encodeURIComponent(args[0])}/comments/${encodeURIComponent(args[1])}/resolve`)
        console.log(`specboard: resolved ${args[0]} ${args[1]}`)
        break
      }
      case 'tidy': {
        if (args.length !== 1 || (values.done && values.abort)) fail(usage)
        const topic = encodeURIComponent(args[0])
        if (values.done) {
          const out = await checkpoints.call(root, `/api/topics/${topic}/tidy/done`)
          console.log(`specboard: pushed ${args[0]} at ${out.head.slice(0, 7)}; checkpoints resume`)
        } else if (values.abort) {
          const out = await checkpoints.call(root, `/api/topics/${topic}/tidy/abort`)
          console.log(`specboard: ${args[0]} is back at ${out.head.slice(0, 7)}; checkpoints resume`)
        } else {
          const out = await checkpoints.call(root, `/api/topics/${topic}/tidy`)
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

// build runs `antora generate <args>` from books' node_modules, as
// `node <books>/node_modules/.bin/antora generate <args>` would: Antora's
// command is the main module, so an extension that finds a package from
// require.main (internal-blocks.js) finds the books' own. Antora exits
// when it is done.
function build (books, args) {
  const bin = join(books, 'node_modules', 'antora', 'bin', 'antora')
  process.argv = [process.execPath, bin, 'generate', ...args]
  const main = new Module(bin, null)
  process.mainModule = main
  main.load(bin)
}

// diagramsOf is the book build's diagrams option for root: the cache Check
// and the preview use, and mmdc (bin/specboard's, or the one the book build
// finds in its node_modules).
const diagramsOf = (root, mmdc, more = {}) => ({ cache_dir: join(root, 'manual', 'build', 'diagrams'), ...(mmdc && { mmdc }), ...more })

// markdownBuild is `build` without a playbook: the book build of root's
// Markdown books (specboard.yml's books with a book.yml, or each --book) at
// --ref (default: the working tree), every page rendered as the team site
// renders it, with no headless Chrome a note. With --against, each book is
// compared with its pages at that ref, a difference with no mark an error
// (book-build.adoc, manual-specboard-check.adoc). It prints each message,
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
        json: { type: 'boolean' },
      },
    }))
  } catch (err) {
    fail(`${err.message}\n${usage}`)
  }
  const root = resolve(values.root)
  const { ref, against } = values
  try {
    const dirs = (values.book ?? (await config.load(root)).books).map((d) => d.replace(/\/+$/, ''))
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
    if (!built) fail(`specboard: no Markdown book (a folder with a book.yml) among ${dirs.join(', ')}${ref ? ` on ${ref}` : ''}`)
    for (const m of messages) console.log(values.json ? JSON.stringify(m) : `${m.level}: ${m.file}:${m.line}: ${m.message}`)
    process.exitCode = messages.some((m) => m.level === 'error') ? 1 : 0
  } catch (err) {
    fail(`specboard: ${err.message}`)
  }
}

// The versions a site has, by the config's branch that is each.
const VERSIONS = [['release', 'released'], ['main', 'next'], ['goal', 'goal']]

// markdownSite is `site`: the book build's site (manual/bookbuild/site.js)
// of root's Markdown books (specboard.yml's books with a book.yml on one of
// the branches) into --out: the team site from the release, main and goal
// branches as Released, Next and Goal, or with --customer, the customer site
// from release. Each branch is the working tree when it is checked out, else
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
    const dirs = []
    for (const dir of cfg.books) if (await markdown(dir)) dirs.push(dir)
    if (!dirs.length) fail(`specboard: no Markdown book (a folder with a book.yml) among ${cfg.books.join(', ')}`)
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
