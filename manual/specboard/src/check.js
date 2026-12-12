// Check: runs, in a request's worktree, the checks the gate runs, and turns
// their output into findings with a path and a line where there is one:
//   - the book build of the books in metafore/books/ (`specboard build --ref
//     --json`) on the request's branch, as it is on disk;
//   - checks.vale (`just vale`'s scripts/vale.sh by default) on the request's
//     changed pages;
//   - the docs audit (the docs-audit skill's docs_audit.py) on checks.audit's
//     path, when specboard.yml sets one.
// The names are the request's config (config.js); the defaults are cove's.
// The build reads branches, not files: the worktree as it is on disk,
// uncommitted edits included, is committed to a temporary branch first
// (with a temporary index, so the request's own index and branch stay as
// they are). The parsers are pure, for the tests. The build runs
// options.check.build when it is set: a command, as [file, ...args], that
// takes the book build's options (bin/specboard's is `specboard build`).
// Without it, it is bin/specboard.js build.
import { execFile } from 'node:child_process'
import { existsSync } from 'node:fs'
import { copyFile, readFile, readdir, rm } from 'node:fs/promises'
import { isAbsolute, join, posix } from 'node:path'
import { randomBytes } from 'node:crypto'
import { fileURLToPath } from 'node:url'
import { BOOKS } from './config.js'
import * as requests from './requests.js'

const AUDIT = 'images/jam-studio-base/image-files/home/agent/.init-agent-data/skills/docs-audit/scripts/docs_audit.py'
// The spec whiteboard's command, whose `build` is the book build.
const SPECBOARD_JS = fileURLToPath(new URL('../bin/specboard.js', import.meta.url))
const TIMEOUT = 10 * 60 * 1000

// run runs a command and resolves with its exit code and output; it never
// rejects on a non-zero exit.
export function run (cmd, args, { cwd, env } = {}) {
  return new Promise((resolve) => {
    execFile(cmd, args, { cwd, env: env ? { ...process.env, ...env } : process.env, maxBuffer: 64 << 20, timeout: TIMEOUT }, (err, stdout, stderr) => {
      resolve({ code: err ? (typeof err.code === 'number' ? err.code : -1) : 0, stdout: String(stdout ?? ''), stderr: String(stderr ?? '') || (err && typeof err.code !== 'number' ? err.message : '') })
    })
  })
}

const tail = (text, n = 3) => text.trim().split('\n').slice(-n).join(' ').slice(0, 400)

// lineOf is the first line of source that holds needle, or null.
export function lineOf (source, needle) {
  const i = source.indexOf(needle)
  return i < 0 ? null : source.slice(0, i).split('\n').length
}

// --- the books' build

// The book build's messages about the change marks (changes/compare.js,
// and `specboard build` when a book is not on the ref it compares with).
const CHANGES_MESSAGE = /with no mark|names no section of|has no change site|is only in the compared version|but has no changes\.md|a change mark with no id|nothing to compare it with/

// parseBuild reads the book build's output (`specboard build --json`): one
// JSON object per line, {level, file, line, message}, file in the
// repository. Each error and warning is a finding; one about the change
// marks is the tool changes', and one that a Changes page section has no
// change site has `section`, its change.
export function parseBuild (stdout) {
  const out = []
  for (const raw of stdout.split('\n')) {
    if (!raw.startsWith('{')) continue
    let m
    try {
      m = JSON.parse(raw)
    } catch {
      continue
    }
    if (!['error', 'warning'].includes(m.level)) continue
    const message = String(m.message ?? '')
    const f = { tool: CHANGES_MESSAGE.test(message) ? 'changes' : 'book build', level: m.level, file: m.file ?? null, line: m.line ?? null, message }
    const section = /^(\S+) has no change site/.exec(message)
    if (section) f.section = section[1]
    out.push(f)
  }
  return out
}

// --- Vale and the docs audit

// parseVale reads Vale's output (its CLI format, as scripts/vale.sh prints
// it, and checks.vale must): a line with the file, then one per alert.
// Errors and warnings fail `just vale`, so they are findings; suggestions
// are not.
export function parseVale (stdout) {
  const out = []
  let file = null
  for (const raw of stdout.replace(/\x1b\[[0-9;]*m/g, '').split('\n')) {
    const line = raw.trimEnd()
    const a = /^\s*(\d+):(\d+)\s+(error|warning|suggestion)\s+(.*?)\s{2,}(\S+)$/.exec(line)
    if (a) {
      if (a[3] !== 'suggestion' && file) out.push({ tool: 'vale', level: a[3], file, line: +a[1], column: +a[2], message: `${a[5]}: ${a[4]}` })
      continue
    }
    const f = /^\s*(\S+\.(?:adoc|md))$/.exec(line)
    if (f) file = f[1]
  }
  return out
}

// parseAudit reads docs_audit.py's report on path (docs/ by default): ERROR
// and WARN lines, "<path in path>: <what>". A dangling link is placed at the
// line that holds it, missing metadata at line 1; read(file) is a page's text.
export async function parseAudit (stdout, { read = async () => null, path = 'docs' } = {}) {
  const out = []
  const lines = stdout.split('\n')
  for (let i = 0; i < lines.length; i++) {
    const m = /^(ERROR|WARN)\s+(.*)$/.exec(lines[i])
    if (!m) continue
    let text = m[2]
    // A duplicated line goes on with the line itself, indented.
    while (i + 1 < lines.length && /^\s{2,}\S/.test(lines[i + 1])) text += ' ' + lines[++i].trim()
    const f = { tool: 'docs audit', level: m[1] === 'ERROR' ? 'error' : 'warning', file: null, line: null, message: text }
    const p = /^([^\s:][^:]*\.(?:adoc|md)): (.*)$/.exec(text)
    if (p) {
      f.file = posix.join(path, p[1])
      f.message = p[2]
      const link = /^(?:dangling link|link to missing anchor) -> (.*)$/.exec(p[2])
      if (link) {
        const src = await read(f.file)
        const href = link[1].split('#')[0] || link[1]
        f.line = src == null ? null : lineOf(src, link[1]) ?? lineOf(src, href)
      } else if (/^missing |missing required field/.test(p[2])) {
        f.line = 1
      }
    }
    out.push(f)
  }
  return out
}

// --- running it

// snapshot commits the worktree as it is on disk, untracked files included,
// on top of its HEAD, with a temporary index, and returns the commit.
async function snapshot (wt, exec) {
  const git = async (args, env) => {
    const r = await exec('git', args, { cwd: wt, env })
    if (r.code !== 0) throw new Error(`git ${args.join(' ')}: ${tail(r.stderr)}`)
    return r.stdout.trim()
  }
  const index = join(wt, '..', `.check-${randomBytes(4).toString('hex')}.index`)
  try {
    const own = await git(['rev-parse', '--path-format=absolute', '--git-path', 'index'])
    if (existsSync(own)) await copyFile(own, index)
    const env = { GIT_INDEX_FILE: index }
    await git(['add', '-A'], env)
    const tree = await git(['write-tree'], env)
    return await git(['commit-tree', tree, '-p', 'HEAD', '-m', 'specboard check'])
  } finally {
    await rm(index, { force: true })
  }
}

// auditArgs are docs_audit.py's arguments for checks.audit: its path, an
// --exclude for each pattern, and --repo-url.
export function auditArgs ({ path, exclude = [], repo_url: repoUrl = null }) {
  return [path, ...exclude.flatMap((x) => ['--exclude', x]), ...(repoUrl ? ['--repo-url', repoUrl] : [])]
}

// command is checks.vale as a program and its arguments, split on spaces:
// a program named by a relative path is in the worktree.
export function command (wt, text) {
  const [cmd, ...args] = text.trim().split(/\s+/)
  return [cmd.includes('/') && !isAbsolute(cmd) ? join(wt, cmd) : cmd, args]
}

// booksOf is the books of a worktree: the folders under metafore/books/
// with a book.yml, by their paths in the repository.
async function booksOf (wt) {
  const entries = await readdir(join(wt, BOOKS), { withFileTypes: true }).catch(() => [])
  return entries.filter((e) => e.isDirectory() && existsSync(join(wt, BOOKS, e.name, 'book.yml'))).map((e) => `${BOOKS}/${e.name}`).sort()
}

// changedPages is the books' pages the request changed since base, on
// disk: not their navs, nor files in images/ or attachments/.
async function changedPages (wt, base, exec, books) {
  const page = (f) => books.some((b) => f.startsWith(b + '/')) && f.endsWith('.md') && posix.basename(f) !== 'nav.md' && !/(^|\/)(images|attachments)\//.test(f)
  const diff = await exec('git', ['diff', '--name-only', '--diff-filter=d', base, '--'], { cwd: wt })
  const others = await exec('git', ['ls-files', '--others', '--exclude-standard'], { cwd: wt })
  return [...new Set((diff.stdout + '\n' + others.stdout).split('\n').filter((f) => page(f) && existsSync(join(wt, f))))].sort()
}

// check runs every tool in the request's worktree and returns its
// findings, the ones with a file and line first, by file and line.
export async function check ({ root, id, exec = run, build: buildCmd = null, log = () => {} }) {
  const wt = requests.worktree(root, id)
  const cfg = await requests.configOf(root, id)
  const git = async (...args) => (await exec('git', args, { cwd: wt })).stdout.trim()
  const read = async (file) => readFile(join(wt, file), 'utf8').catch(() => null)
  await exec('git', ['fetch', '--quiet', 'origin', cfg.main], { cwd: wt })
  const base = await git('merge-base', 'HEAD', `origin/${cfg.main}`)
  const books = await booksOf(wt)
  const changed = base ? await changedPages(wt, base, exec, books) : []
  const findings = []
  const failed = (tool, message) => findings.push({ tool, level: 'error', file: null, line: null, message })
  if (!base) failed('check', `no merge base with origin/${cfg.main}`)

  const made = []
  try {
    const head = await snapshot(wt, exec)
    const request = `specboardcheck/${randomBytes(4).toString('hex')}/request`
    await exec('git', ['branch', '-f', request, head], { cwd: root })
    made.push(request)
    const [bookbuild, ...pre] = buildCmd ?? [process.execPath, SPECBOARD_JS, 'build']
    // The books: the book build, its messages at their files and lines.
    const build = async () => {
      const r = await exec(bookbuild, [...pre, '--root', root, '--ref', request, ...books.flatMap((b) => ['--book', b]), '--json'], { cwd: root })
      const got = parseBuild(r.stdout)
      if (r.code !== 0 && !got.some((f) => f.level === 'error')) failed('book build', `the books' build failed: ${tail(r.stderr || r.stdout)}`)
      for (const { section, ...f } of got) findings.push(f)
    }
    const vale = async () => {
      if (!cfg.checks.vale || !changed.length) return
      const [cmd, args] = command(wt, cfg.checks.vale)
      const r = await exec(cmd, [...args, ...changed], { cwd: wt })
      const got = parseVale(r.stdout)
      if (r.code !== 0 && !got.length) failed('vale', `just vale failed: ${tail(r.stderr || r.stdout)}`)
      findings.push(...got)
    }
    const audit = async () => {
      if (!cfg.checks.audit) return
      const r = await exec('python3', [join(wt, AUDIT), ...auditArgs(cfg.checks.audit)], { cwd: wt })
      const got = await parseAudit(r.stdout, { read, path: cfg.checks.audit.path })
      if (r.code > 1 || (r.code !== 0 && !got.some((f) => f.level === 'error'))) failed('docs audit', `the audit failed: ${tail(r.stderr || r.stdout)}`)
      // Its warnings are advisory: only those on the request's pages show.
      findings.push(...got.filter((f) => f.level === 'error' || changed.includes(f.file)))
    }
    await Promise.all([books.length ? build() : null, vale(), audit()])
  } catch (err) {
    failed('check', err.message)
  } finally {
    if (made.length) await exec('git', ['branch', '-D', ...made], { cwd: root }).catch(() => {})
  }
  return dedupe(findings)
}

// The order of findings at the same line.
const TOOLS = ['book build', 'changes', 'vale', 'docs audit', 'check']

// dedupe drops a finding reported twice, and sorts them: by file, line and
// tool, those with no line after the file's others and those with no file
// last.
export function dedupe (findings) {
  const seen = new Map()
  const out = []
  for (const f of findings) {
    const key = [f.tool, f.file, f.line, f.message].join('\u0000')
    if (seen.has(key)) continue
    const copy = { ...f }
    seen.set(key, copy)
    out.push(copy)
  }
  return out.sort((a, b) => (a.file == null) - (b.file == null) || (a.file ?? '').localeCompare(b.file ?? '') || (a.line ?? Number.MAX_SAFE_INTEGER) - (b.line ?? Number.MAX_SAFE_INTEGER) || TOOLS.indexOf(a.tool) - TOOLS.indexOf(b.tool))
}

// mount adds the routes: POST runs Check on a request (or joins the one
// running), GET is its last result: {running, at, findings}.
export function mount (app) {
  const results = new Map() // request id → {running, at, findings}
  const running = new Map() // request id → Promise
  const exec = app.options.check?.exec ?? run

  app.route('GET', '/api/requests/:id/check', async ({ params }) => {
    await app.worktree(params.id)
    return { running: running.has(params.id), ...(results.get(params.id) ?? { at: null, findings: [] }) }
  })
  app.route('POST', '/api/requests/:id/check', async ({ params }) => {
    const id = params.id
    await app.worktree(id)
    if (!running.has(id)) {
      const p = (async () => {
        await app.cosync?.flush(id)
        const findings = await check({ root: app.root, id, exec, build: app.options.check?.build, log: app.log })
        results.set(id, { at: Date.now(), findings })
      })().finally(() => running.delete(id))
      running.set(id, p)
    }
    await running.get(id)
    return { running: false, ...results.get(id) }
  })
  app.events.on('request-closed', ({ id }) => results.delete(id))
}
