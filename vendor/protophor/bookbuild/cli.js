#!/usr/bin/env node
// cli.js: the book build's site (site.js) from the command line, for cove's
// builds of the Markdown books in metafore/books/ (book-build.md, "Cove's builds of
// metafore/books/"): `just manual`, `just manual-site`, `just manual-check`,
// scripts/manual.sh, the gate and the team site's
// workflow.
//
//   node bookbuild/cli.js --out <dir> [--customer] [--base <path>] [--strict]
//     [--unmarked show] [--requests <id,…|all>] [--root <repo>] [--tree <version>] [--branch <branch>=<version>...] [<book>...]
//
// Each <book> is a folder in the repository at --root (default: the git
// repository of the current directory). The repository's protophor.yml
// (config.js) gives the team site's title, and the customer site's book,
// base and link back; a customer build of a repository whose protophor.yml
// has no site.customer fails. --tree builds the working tree as
// <version>, listed after the branches when there are some (as
// scripts/manual-books.sh's site builds main's requests as Goal). Each
// --branch builds <branch> as <version>: the working tree when it is the
// branch checked out and there is no --tree, else the local branch, else
// origin's, else the commit it names (HEAD, say); one that is none is skipped,
// with a warning.
// --customer is the customer build (default: team; the team build publishes
// --root's metafore/map.yml and its requests' states, site.js), of
// site.customer.book when there is no <book>; --base the site's path on its
// host, for 404.html (default: site.customer.base for the customer build);
// --unmarked show lists a Goal difference from Next with no change mark as
// Not marked instead of failing (changes.js);
// --requests builds the working tree with those requests applied and marked,
// or all of them (requests/overlay.js). It prints each message as
// `level: book/version: file:line: message` and exits 1 when one is an error,
// or, with --strict, a warning; 2 when it can't run.
import { execFileSync } from 'node:child_process'
import path from 'node:path'
import { parseArgs } from 'node:util'
import { load } from './config.js'
import { OPTIONS, USAGE } from './options.js'
import { site } from './site.js'

const usage = `usage: cli.js ${USAGE}`

function fail (message) {
  console.error(`bookbuild: ${message}`)
  process.exit(2)
}

let values, positionals
try {
  ({ values, positionals } = parseArgs({
    allowPositionals: true,
    options: OPTIONS
  }))
} catch (err) {
  fail(`${err.message}\n${usage}`)
}
if (values.unmarked !== undefined && !['show', 'error'].includes(values.unmarked)) fail(`--unmarked ${values.unmarked}: show or error`)
const requests = values.requests === 'all' ? 'all' : values.requests?.split(',').map((id) => id.trim()).filter(Boolean)
if (values.requests !== undefined && !requests?.length) fail(`--requests ${values.requests}: request ids, or all`)
if (!values.out || (!values.tree && !values.branch)) fail(usage)

const git = (root, ...args) => {
  try {
    return execFileSync('git', ['-C', root, ...args], { stdio: ['ignore', 'pipe', 'ignore'] }).toString('utf8').trim()
  } catch {
    return null
  }
}
const root = path.resolve(values.root ?? git(process.cwd(), 'rev-parse', '--show-toplevel') ?? fail('not in a git repository: give --root'))
let cfg
try {
  cfg = load(root)
} catch (err) {
  fail(err.message)
}
const customer = values.customer && (cfg.site.customer ?? fail('protophor.yml has no site.customer: the repository has no customer site'))
if (customer && !positionals.length) positionals.push(`metafore/books/${customer.book}`)
if (!positionals.length) fail(usage)

const branches = []
const current = git(root, 'branch', '--show-current')
for (const b of values.branch ?? []) {
  const [name, version] = b.split('=')
  if (!name || !version) fail(`--branch ${b}: not <branch>=<version>`)
  // With --tree, the working tree is that version: the branch is its commit.
  if (name === current && !values.tree) branches.push({ version })
  else {
    const ref = [`refs/heads/${name}`, `refs/remotes/origin/${name}`, name].find((r) => git(root, 'rev-parse', '--verify', '--quiet', `${r}^{commit}`))
    if (ref) branches.push({ ref, version })
    else console.warn(`bookbuild: no branch ${name}, nor origin/${name}: the site has no ${version} version`)
  }
}
if (values.tree) branches.push({ version: values.tree })
if (!branches.length) fail('none of the branches is there: no site')

const build = values.customer ? 'customer' : 'team'
const out = path.resolve(values.out)
const r = await site({
  books: positionals.map((dir) => ({ dir: path.join(root, dir), branches })),
  build,
  out,
  root,
  ...(customer ? { back: customer.back } : { title: cfg.site.title }),
  base: values.base ?? customer?.base,
  ...(values.unmarked && { unmarked: values.unmarked }),
  ...(requests && { requests })
})
for (const m of r.messages) {
  const where = [m.book, m.version].filter(Boolean).join('/')
  console.log(`${m.level}: ${where}${where ? ': ' : ''}${m.file}:${m.line}: ${m.message}`)
}
const failed = r.messages.filter((m) => m.level === 'error' || (values.strict && m.level === 'warning')).length
console.log(`bookbuild: ${failed ? 'failed to write' : 'wrote'} the ${build} site of ${positionals.join(', ')} (${branches.map((b) => b.version).join(', ')}) to ${out}${failed ? `: ${failed} ${values.strict ? 'errors and warnings' : 'errors'}` : ''}`)
process.exitCode = failed ? 1 : 0
