// Check: runs, in a topic's worktree, what the gate on goal runs, and turns
// its output into findings with a path and a line where there is one:
//   - the books' build with unmarked differences as errors, twice: against
//     the topic's merge base with origin's goal (this topic's marks) and
//     against its merge base with origin's main (as the gate on goal does).
//     For the Markdown books, the book build (`specboard build --ref
//     --against --json`); for the AsciiDoc books, Antora, with
//     specboard.yml's playbook and changes.js set to `unmarked: error`;
//   - checks.vale (`just vale`'s scripts/vale.sh by default) on the topic's
//     changed pages;
//   - the docs audit (the docs-audit skill's docs_audit.py) on checks.audit's
//     path (docs/ by default).
// The names are the topic's config (config.js); the defaults are cove's.
// The build reads branches, not files: the worktree as it is on disk,
// uncommitted edits included, is committed to a temporary branch first
// (with a temporary index, so the topic's own index and branch stay as
// they are). The parsers are pure, for the tests. The builds run
// options.check.antora when it is set: a command, as [file, ...args], that
// takes either Antora's options and a playbook or the book build's options
// (bin/specboard's is `specboard build`). Without it, Antora is
// manual/node_modules' and the book build is bin/specboard.js build.
import { execFile } from 'node:child_process'
import { existsSync } from 'node:fs'
import { copyFile, mkdir, readFile, rm, writeFile } from 'node:fs/promises'
import { dirname, isAbsolute, join, posix } from 'node:path'
import { randomBytes } from 'node:crypto'
import { fileURLToPath } from 'node:url'
import YAML from 'yaml'
import { DEFAULTS, pagePattern } from './config.js'
import { kindOf } from './books.js'
import { openBlock } from './marks.js'
import * as topics from './topics.js'

const AUDIT = 'images/jam-studio-base/image-files/home/agent/.init-agent-data/skills/docs-audit/scripts/docs_audit.py'
// The changes.js Check adds to a playbook that names none: cove's copy.
const CHANGES_JS = fileURLToPath(new URL('../../../standards/extensions/changes.js', import.meta.url))
// The diagrams.js Check builds with in place of the playbook's: cove's copy,
// which has missing_browser (packaged, lib/standards/extensions/).
const DIAGRAMS_JS = fileURLToPath(new URL('../../../standards/extensions/diagrams.js', import.meta.url))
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

// --- locating text in a page

const words = (s) => (s.toLowerCase().match(/[\p{L}\p{N}]+/gu) || [])
const decode = (s) => s.replace(/&#(\d+);/g, (_, n) => String.fromCodePoint(+n)).replace(/&amp;/g, '&').replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&quot;/g, '"')

// locate is the 1-based line of source where the text of snippet starts, by
// its words (the markup between them aside), or null. A snippet cut short
// ends in "...". The line where most of its first words match in a row wins,
// and at least three (or all, when fewer) must.
export function locate (source, snippet) {
  const want = words(decode(String(snippet).replace(/\.\.\.$/, '')))
  if (!want.length) return null
  const have = []
  source.split('\n').forEach((text, i) => { for (const w of words(text)) have.push({ w, line: i + 1 }) })
  let best = null
  let bestLen = 0
  for (let i = 0; i < have.length; i++) {
    let n = 0
    while (n < want.length && i + n < have.length && have[i + n].w === want[n]) n++
    // The last word of a cut snippet may be cut too.
    if (n === want.length - 1 && i + n < have.length && have[i + n].w.startsWith(want[n])) n++
    if (n > bestLen) {
      best = have[i].line
      bestLen = n
      if (n === want.length) break
    }
  }
  return bestLen >= Math.min(3, want.length) ? best : null
}

// lineOf is the first line of source that holds needle, or null.
export function lineOf (source, needle) {
  const i = source.indexOf(needle)
  return i < 0 ? null : source.slice(0, i).split('\n').length
}

// --- the books' build

// parseAntora reads Antora's JSON log (--log-format json): one finding per
// message at warn or above on the topic's branch (or with no file), and one
// per line of changes.js's error. Each finding: {tool, level, file, line,
// message} (file relative to the repository; changes.js names it relative to
// its book, so its finding has `book: null` and `page`, the path in the book,
// for resolve to place), plus `snippet`, the text changes.js quotes.
export function parseAntora (stdout, { ref } = {}) {
  const out = []
  for (const raw of stdout.split('\n')) {
    if (!raw.startsWith('{')) continue
    let e
    try {
      e = JSON.parse(raw)
    } catch {
      continue
    }
    if (!['warn', 'error', 'fatal'].includes(e.level)) continue
    const msg = String(e.msg ?? '')
    if (e.level === 'fatal' && msg.startsWith('changes.js:')) {
      for (const line of msg.split('\n').slice(1)) {
        const f = parseChanges(line.trim())
        if (f) out.push(f)
      }
      continue
    }
    if (ref && e.source?.refname && e.source.refname !== ref) continue
    out.push({
      tool: 'antora',
      level: e.level === 'warn' ? 'warning' : 'error',
      file: e.file?.path ?? null,
      line: e.file?.line ?? null,
      message: msg,
    })
  }
  return out
}

// parseChanges reads one error of changes.js: "<page>: <what>", where page
// is the page's path in its book, or "<version>: <what>" for a book.
export function parseChanges (text) {
  if (!text) return null
  const m = /^(\S+?): (.*)$/s.exec(text)
  const f = { tool: 'changes.js', level: 'error', file: null, line: null, message: text }
  if (!m || !m[1].endsWith('.adoc')) return f
  f.page = m[1]
  f.message = m[2]
  let q
  if ((q = /^(?:changed text with no mark): "(.*)"$/s.exec(m[2]))) f.snippet = q[1]
  else if ((q = /^the mark (\S+) names no section/.exec(m[2]))) f.mark = q[1]
  else if ((q = /^(\S+) has no change site/.exec(m[2]))) f.section = q[1]
  return f
}

// resolve gives a changes.js finding its file in the repository and its
// line: the book whose page holds the text it quotes, else the one the
// topic changed, else the one that has the page. read(file) is the page's
// text or null.
export async function resolve (f, { read, changed = [], books = DEFAULTS.books }) {
  if (!f.page) return f
  const cands = []
  for (const book of books) {
    const file = `${book}/${f.page}`
    const text = await read(file)
    if (text != null) cands.push({ file, text })
  }
  let line = null
  let pick = null
  for (const c of cands) {
    const l = f.snippet != null
      ? locate(c.text, f.snippet)
      : f.mark != null
        ? lineOf(c.text, `change=${f.mark}`) ?? lineOf(c.text, `change::${f.mark}`) ?? lineOf(c.text, `:page-change: ${f.mark}`)
        : f.section != null ? lineOf(c.text, `[#${f.section}]`) : null
    if (l != null) {
      pick = c
      line = l
      break
    }
  }
  pick ??= cands.find((c) => changed.includes(c.file)) ?? cands[0]
  const { page, snippet, mark, section, ...rest } = f
  return { ...rest, file: pick?.file ?? null, line }
}

// playbook is the team playbook (the worktree's copy of specboard.yml's
// playbook, at path) made to build the books from two branches of root, as
// Goal (topic) against Next (base), with changes.js failing on an unmarked
// difference (added when the playbook names none), each page's source lines
// in the log, no search index, and its site in out. Its diagrams.js is cove's
// copy, with `missing_browser: note`, so a repository whose standards/
// predates the option still builds without headless Chrome: each diagram
// shows its source, and the build's one warning is one finding. Its paths are
// absolute, so it runs from anywhere; the UI bundle and diagram cache are
// root's (`just specboard` fetches them).
export function playbook (text, { wt, root, topic, base, out, mmdc = null, path = DEFAULTS.playbook }) {
  const pb = YAML.parse(text)
  const dir = dirname(join(wt, path))
  const abs = (p) => (typeof p === 'string' && p.startsWith('.') ? join(dir, p) : p)
  const branches = [base, topic]
  const version = { [base]: 'next', [topic]: 'goal' }
  // The site's start page, in Goal.
  if (pb.site?.start_page) pb.site.start_page = `goal@${pb.site.start_page.replace(/^[^@:]*@/, '')}`
  for (const s of pb.content.sources) Object.assign(s, { url: root, branches, version })
  pb.antora = { ...pb.antora }
  pb.antora.extensions = (pb.antora.extensions ?? [])
    .filter((e) => !String(e.require ?? e).includes('lunr-extension'))
    .map((e) => (typeof e === 'string' ? { require: e } : e))
  if (!pb.antora.extensions.some((e) => e.require.endsWith('/changes.js'))) {
    pb.antora.extensions.push({ require: CHANGES_JS, versions: { goal: 'next' } })
  }
  for (const e of pb.antora.extensions) {
    e.require = abs(e.require)
    for (const b of e.books ?? []) Object.assign(b, { dir: root, branches, version })
    if (e.require.endsWith('/changes.js')) e.unmarked = 'error'
    if (e.require.endsWith('/diagrams.js')) {
      e.require = DIAGRAMS_JS
      e.missing_browser = 'note'
      e.cache_dir = join(root, 'manual', 'build', 'diagrams')
      if (mmdc) e.mmdc = mmdc
    }
  }
  pb.asciidoc = { ...pb.asciidoc, sourcemap: true }
  if (pb.asciidoc.extensions) pb.asciidoc.extensions = pb.asciidoc.extensions.map(abs)
  pb.ui = { ...pb.ui, bundle: { ...pb.ui?.bundle, url: join(root, 'manual', 'build', 'ui-spring.zip') } }
  if (pb.ui.supplemental_files) pb.ui.supplemental_files = abs(pb.ui.supplemental_files)
  pb.output = { ...pb.output, dir: out }
  pb.runtime = { ...pb.runtime, fetch: false }
  return YAML.stringify(pb)
}

// The book build's messages about goal's change marks (changes/compare.js,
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

// changedPages is the books' pages the topic changed since base, on disk: an
// AsciiDoc book's files in its modules, a Markdown book's pages (not its
// navs, nor files in images/ or attachments/).
async function changedPages (wt, base, exec, cfg) {
  const ADOC = pagePattern(cfg, 'module')
  const md = cfg.books.filter((b) => kindOf(wt, b) === 'markdown')
  const PAGE = { test: (f) => ADOC.test(f) || (md.some((b) => f.startsWith(b + '/')) && f.endsWith('.md') && posix.basename(f) !== 'nav.md' && !/(^|\/)(images|attachments)\//.test(f)) }
  const diff = await exec('git', ['diff', '--name-only', '--diff-filter=d', base, '--'], { cwd: wt })
  const others = await exec('git', ['ls-files', '--others', '--exclude-standard'], { cwd: wt })
  return [...new Set((diff.stdout + '\n' + others.stdout).split('\n').filter((f) => PAGE.test(f) && existsSync(join(wt, f))))].sort()
}

// check runs every tool in the topic's worktree and returns its findings,
// the ones with a file and line first, by file and line.
export async function check ({ root, topic, exec = run, antora: antoraCmd = null, mmdc = null, log = () => {} }) {
  const wt = topics.worktree(root, topic)
  const cfg = await topics.configOf(root, topic)
  const change = await topics.changeOf(root, topic)
  const git = async (...args) => (await exec('git', args, { cwd: wt })).stdout.trim()
  const read = async (file) => readFile(join(wt, file), 'utf8').catch(() => null)
  await exec('git', ['fetch', '--quiet', 'origin', cfg.goal, cfg.main], { cwd: wt })
  // A finding says goal or main, whatever the branches are named.
  const branchOf = { goal: cfg.goal, main: cfg.main }
  const goalBase = await git('merge-base', 'HEAD', `origin/${cfg.goal}`)
  const mainBase = await git('merge-base', 'HEAD', `origin/${cfg.main}`)
  const changed = goalBase ? await changedPages(wt, goalBase, exec, cfg) : []
  const findings = []
  const failed = (tool, message) => findings.push({ tool, level: 'error', file: null, line: null, message })
  // A Markdown page with a block still open is not marked: its changes show
  // as unmarked, and this says why.
  for (const file of changed.filter((f) => f.endsWith('.md'))) {
    const open = openBlock((await read(file)) ?? '')
    if (open) findings.push({ tool: 'changes', level: 'warning', file, line: open.line, message: `the ${open.what} here is open to the end of the page, so the board does not mark the page's changes until it is closed` })
  }

  const id = randomBytes(4).toString('hex')
  // No - or _ in a branch name: Antora camel-cases an extension's config keys.
  const ref = (what) => `specboardcheck/${id}/${what}`
  const work = join(root, 'manual', 'build', 'specboard-check')
  const made = []
  try {
    const head = await snapshot(wt, exec)
    await exec('git', ['branch', '-f', ref('topic'), head], { cwd: root })
    made.push(ref('topic'))
    await mkdir(work, { recursive: true })
    const markdownBooks = cfg.books.filter((b) => kindOf(wt, b) === 'markdown')
    const asciidocBooks = cfg.books.filter((b) => kindOf(wt, b) === 'asciidoc')
    const [antora, ...pre] = antoraCmd ?? [join(root, 'manual', 'node_modules', '.bin', 'antora')]
    const [bookbuild, ...bpre] = antoraCmd ?? [process.execPath, SPECBOARD_JS, 'build']
    const bases = {}
    for (const [against, base] of [['goal', goalBase], ['main', mainBase]]) {
      if (!base) {
        failed('check', `no merge base with origin/${branchOf[against]}`)
        continue
      }
      await exec('git', ['branch', '-f', ref(against), base], { cwd: root })
      made.push(ref(against))
      bases[against] = ref(against)
    }
    const add = async (f, against) => {
      // Against goal, only this topic's sections must have a site.
      if (against === 'goal' && f.section && f.section !== change) return
      const { section, ...rest } = f
      findings.push({ ...rest, ...((f.tool === 'changes.js' || f.tool === 'changes') && { against }) })
    }
    // The Markdown books: the book build, its messages at their files and lines.
    const markdownBuild = async (against) => {
      const r = await exec(bookbuild, [...bpre, '--root', root, '--ref', ref('topic'), '--against', bases[against], ...markdownBooks.flatMap((b) => ['--book', b]), '--json'], { cwd: root })
      const got = parseBuild(r.stdout)
      if (r.code !== 0 && !got.some((f) => f.level === 'error')) failed('book build', `the books' build failed: ${tail(r.stderr || r.stdout)}`)
      for (const f of got) await add(f, against)
    }
    // The AsciiDoc books: Antora with the playbook.
    const pbText = asciidocBooks.length && cfg.playbook ? await readFile(join(wt, cfg.playbook), 'utf8') : null
    const build = async (against) => {
      const out = join(work, `${id}-${against}`)
      const file = `${out}.yml`
      try {
        await writeFile(file, playbook(pbText, { wt, root, topic: ref('topic'), base: bases[against], out, mmdc, path: cfg.playbook }))
        const r = await exec(antora, [...pre, '--log-format', 'json', '--log-level', 'warn', file], { cwd: join(root, 'manual') })
        const got = parseAntora(r.stdout, { ref: ref('topic') })
        if (r.code !== 0 && !got.some((f) => f.level === 'error')) failed('antora', `the books' build failed: ${tail(r.stderr || r.stdout)}`)
        for (const f of got) {
          if (against === 'goal' && f.section && f.section !== change) continue
          await add(await resolve(f, { read, changed, books: asciidocBooks }), against)
        }
      } finally {
        await rm(out, { recursive: true, force: true })
        await rm(file, { force: true })
      }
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
      // Its warnings are advisory: only those on the topic's pages show.
      findings.push(...got.filter((f) => f.level === 'error' || changed.includes(f.file)))
    }
    const builds = []
    if (asciidocBooks.length) {
      if (!cfg.playbook) failed('antora', `${asciidocBooks.join(', ')}: AsciiDoc books, and specboard.yml names no playbook to build them with`)
      else if (!existsSync(antora)) failed('antora', 'the books\' build is not installed: `just specboard` installs manual/\'s packages')
      else builds.push(...Object.keys(bases).map((a) => build(a)))
    }
    if (markdownBooks.length) builds.push(...Object.keys(bases).map((a) => markdownBuild(a)))
    await Promise.all([...builds, vale(), audit()])
  } catch (err) {
    failed('check', err.message)
  } finally {
    if (made.length) await exec('git', ['branch', '-D', ...made], { cwd: root }).catch(() => {})
  }
  return dedupe(findings)
}

// The order of findings at the same line.
const TOOLS = ['antora', 'changes.js', 'book build', 'changes', 'vale', 'docs audit', 'check']

// dedupe drops a finding both builds report, and sorts them: by file, line
// and tool, those with no line after the file's others and those with no file
// last.
export function dedupe (findings) {
  const seen = new Map()
  const out = []
  for (const f of findings) {
    const key = [f.tool, f.file, f.line, f.message].join('\u0000')
    const was = seen.get(key)
    if (was) {
      if (f.against && was.against !== f.against) was.against = 'goal and main'
      continue
    }
    const copy = { ...f }
    seen.set(key, copy)
    out.push(copy)
  }
  return out.sort((a, b) => (a.file == null) - (b.file == null) || (a.file ?? '').localeCompare(b.file ?? '') || (a.line ?? Number.MAX_SAFE_INTEGER) - (b.line ?? Number.MAX_SAFE_INTEGER) || TOOLS.indexOf(a.tool) - TOOLS.indexOf(b.tool))
}

// mount adds the routes: POST runs Check on a topic (or joins the one
// running), GET is its last result: {running, at, findings}.
export function mount (app) {
  const results = new Map() // topic → {running, at, findings}
  const running = new Map() // topic → Promise
  const exec = app.options.check?.exec ?? run

  app.route('GET', '/api/topics/:topic/check', async ({ params }) => {
    await app.worktree(params.topic)
    return { running: running.has(params.topic), ...(results.get(params.topic) ?? { at: null, findings: [] }) }
  })
  app.route('POST', '/api/topics/:topic/check', async ({ params }) => {
    const topic = params.topic
    await app.worktree(topic)
    if (!running.has(topic)) {
      const p = (async () => {
        await app.cosync?.flush(topic)
        const findings = await check({ root: app.root, topic, exec, antora: app.options.check?.antora, mmdc: app.mmdc, log: app.log })
        results.set(topic, { at: Date.now(), findings })
      })().finally(() => running.delete(topic))
      running.set(topic, p)
    }
    await running.get(topic)
    return { running: false, ...results.get(topic) }
  })
  app.events.on('topic-closed', ({ topic }) => results.delete(topic))
}
