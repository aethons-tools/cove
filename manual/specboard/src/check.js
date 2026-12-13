// Check: runs, in a request's worktree, what the gate runs on a request,
// and turns its output into findings with a place where there is one
// (manual-specboard-check.md):
//   - `just request check` (the request tooling's requests/check.js, in
//     the check worker, check-worker.js, with overlay): the findings about
//     the request, and any error;
//   - the book build of the books with the request and its `after` applied
//     (`specboard build --requests <id> --json`, below);
//   - checks.vale (`just vale`'s scripts/vale.sh by default) on the
//     request's text: each page it changes, applied, and each page it adds,
//     written to a temporary folder in its book, as Vale skips
//     metafore/requests/;
//   - the docs audit (the docs-audit skill's docs_audit.py) on checks.audit's
//     path, when specboard.yml sets one, Vale's folder left out.
// The names are the request's config (config.js); the defaults are cove's.
// The request tooling reads the worktree's files, uncommitted edits
// included. A line of a page with the requests applied goes to the line it
// came from (placer): in a slot's text, the slot's line in its request.yml,
// else the page's own line. The parsers are pure, for the tests. The build
// runs options.check.build when it is set: a command, as [file, ...args],
// that takes the book build's options (bin/specboard's is `specboard
// build`). Without it, it is bin/specboard.js build.
import { execFile } from 'node:child_process'
import { readFileSync } from 'node:fs'
import { mkdir, readdir, readFile, rm, writeFile } from 'node:fs/promises'
import { dirname, isAbsolute, join, posix } from 'node:path'
import { randomBytes } from 'node:crypto'
import { fileURLToPath, pathToFileURL } from 'node:url'
import { Worker } from 'node:worker_threads'
import diff from 'fast-diff'
import { BOOKS, CHECK_DIR, REQUESTS } from './config.js'
import { BOOKBUILD } from './render.js'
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

// --- placing a finding

// lineStart is the offset where line n (1-based) of text starts: the end of
// text when it has fewer lines.
export function lineStart (text, n) {
  let at = 0
  for (let i = 1; i < n; i++) {
    const nl = text.indexOf('\n', at)
    if (nl < 0) return text.length
    at = nl + 1
  }
  return at
}

// lineAt is the line (1-based) of text that offset is on.
export function lineAt (text, offset) {
  let n = 1
  for (let nl = text.indexOf('\n'); nl >= 0 && nl < offset; nl = text.indexOf('\n', nl + 1)) n++
  return n
}

// toMarked maps an offset of a page's text with requests applied, marked
// or not, to the same character of its marked text with places, which
// holds it with more markers (requests/overlay.js): a character that text
// lacks (a character reference's), to where it would be.
export function toMarked (applied, marked) {
  const parts = diff(applied, marked)
  return (offset) => {
    let a = 0
    let m = 0
    for (const [op, s] of parts) {
      if (op === diff.EQUAL) {
        if (offset < a + s.length) return m + offset - a
        a += s.length
        m += s.length
      } else if (op === diff.DELETE) {
        if (offset < a + s.length) return m
        a += s.length
      } else {
        m += s.length
      }
    }
    return m
  }
}

// sourceAt is where the text with places map (lib/places.js) at offset
// comes from: {src, from} of the first character there, or after it, that
// is not a marker's; null when there is none.
export function sourceAt (map, offset) {
  let at = 0
  for (const r of map) {
    if (r.src && offset < at + r.len) return { src: r.src, from: r.from + Math.min(Math.max(offset - at, 0), r.n) }
    at += r.len
  }
  return null
}

// charAt is the place of the character at offset of the text with places
// map: {src, from}, src null for a marker's; a character a run stands for
// none of (a part of a character reference, a marker that keeps its
// anchor's place) has n 0.
function charAt (map, offset) {
  let at = 0
  for (const r of map) {
    if (offset < at + r.len) return { src: r.src, from: r.from + Math.min(offset - at, r.n), n: r.n }
    at += r.len
  }
  return { src: null, from: 0, n: 0 }
}

// anchorAt is where, in the page's own source, the text at offset of the
// text with places map stands: the end of the last run of the page's own
// text before it.
function anchorAt (map, offset) {
  let at = 0
  let from = 0
  for (const r of map) {
    if (at >= offset) break
    if (r.src === 'p') from = r.from + (offset < at + r.len ? Math.min(offset - at, r.n) : r.n)
    at += r.len
  }
  return from
}

// The parts of a message that quote the text it is about: "…" and what
// follows its last ': ' (`link to a page that isn't there: gone.md`), if
// it has one.
const needles = (message = '') => {
  const colon = message.lastIndexOf(': ')
  return [...[...message.matchAll(/"([^"]+)"/g)].map((m) => m[1]), ...(colon < 0 ? [] : [message.slice(colon + 2).trim()])].filter((n) => n.length > 1 && n !== message)
}

// placer places a line of a page with requests applied: o is the request
// tooling's overlay() with places, source(file) a file's text in the
// repository and yml(req) requestYml's (requests/check.js) for a request.
// place(page, line, text, {column, message}) takes the page by its path
// under metafore/books/ and a line of text, the page's marked text by
// default: its text with the same requests applied, marked or not, and with
// or without places (a change's old text). The line's text comes from the
// page's own source, from slots' text, or both (an inline change): with
// column, the character there says which; else the part that holds what
// message quotes, else a slot's. It returns {file, line, page, place}: in
// a slot's text, file is the slot's request.yml and line the line there,
// with req, slot, slotLine, the line in the slot's text, and pageLine, the
// page's own line the change is at; else the page's own file (in the
// requests' folder for a page a request adds) and line. page is the page's
// path in the repository; place is `<src>:<offset>`, where it is in the
// page's own source (p) or a slot's text (s:<req>/<slot>), as the rendered
// page's data-place has them.
export function placer (o, { source, yml }) {
  const added = new Map(o.applied.flatMap((id) => o.changes.get(id).added.map((p) => [p, id])))
  const maps = new Map() // page → text → toMarked's map
  return (page, line, text = o.marked.get(page), { column = null, message = '' } = {}) => {
    const file = added.has(page) ? `${REQUESTS}/${added.get(page)}/${page}` : `${BOOKS}/${page}`
    const at = { file, line, page: `${BOOKS}/${page}` }
    const marked = o.marked.get(page)
    const map = o.places?.get(page)
    if (marked === undefined || !map || line == null || text == null) return at
    let toM = (x) => x
    if (text !== marked) {
      if (!maps.has(page)) maps.set(page, new Map())
      const of = maps.get(page)
      if (!of.has(text)) of.set(text, toMarked(text, marked))
      toM = of.get(text)
    }
    const start = lineStart(text, line)
    const nl = text.indexOf('\n', start)
    const end = nl < 0 ? text.length : nl
    // The line's parts, each from one source: {src, from, x, y}, x to y in text.
    const parts = []
    for (let i = start; i < end; i++) {
      const c = charAt(map, toM(i))
      if (!c.src || !c.n) continue
      const last = parts.at(-1)
      // A part goes on only where its source does: a deletion can join
      // text from far apart in one line.
      if (last?.src === c.src && last.y === i && c.from === last.from + (i - last.x)) last.y = i + 1
      else parts.push({ src: c.src, from: c.from, x: i, y: i + 1 })
    }
    let s = null
    if (column != null) {
      const i = start + column - 1
      s = parts.find((p) => p.x <= i && i < p.y)
      if (s) s = { src: s.src, from: s.from + i - s.x }
    }
    if (!s && parts.length) {
      const slots = parts.filter((p) => p.src !== 'p')
      for (const n of needles(message)) {
        for (const p of [...slots, ...parts.filter((q) => q.src === 'p')]) {
          const k = text.slice(p.x, p.y).indexOf(n)
          if (k >= 0) {
            s = { src: p.src, from: p.from + k }
            break
          }
        }
        if (s) break
      }
      s ??= { src: (slots[0] ?? parts[0]).src, from: (slots[0] ?? parts[0]).from }
    }
    s ??= sourceAt(map, toM(start))
    if (!s) return at
    if (s.src === 'p') {
      const own = source(file)
      return own == null ? at : { ...at, line: lineAt(own, s.from), place: `p:${s.from}` }
    }
    const cut = s.src.indexOf('/')
    const req = s.src.slice(2, cut)
    const slot = s.src.slice(cut + 1)
    const slotText = o.requests.get(req)?.slots.get(slot)?.text
    if (slotText == null) return at
    const slotLine = lineAt(slotText, s.from)
    const y = yml(req)
    const own = source(file)
    const pageLine = own == null ? undefined : lineAt(own, anchorAt(map, toM(start)))
    return { file: y.file, line: y.textLine(slot, slotLine), page: at.page, req, slot, slotLine, ...(pageLine !== undefined && { pageLine }), place: `${s.src}:${s.from}` }
  }
}

// --- the request check and the books' build

// requestFindings are `just request check`'s findings (requests/check.js's
// check()) that Check shows for request id: each about the request, and
// each error, as an error fails the gate. A decision is a warning: the
// request can merge with it, but not be applied; a note is not shown.
export function requestFindings (findings, id) {
  return findings
    .filter((f) => f.level === 'error' || (f.req === id && f.level === 'decision'))
    .map((f) => ({ tool: 'request check', level: f.level === 'error' ? 'error' : 'warning', file: f.file ?? null, line: f.line ?? null, message: `${f.code}: ${f.message}`, ...(f.req !== undefined && { req: f.req }), ...(f.slot !== undefined && { slot: f.slot }) }))
}

// The place fields a build message can carry, besides file and line.
const PLACE = ['page', 'req', 'slot', 'slotLine', 'pageLine', 'place']

// parseBuild reads the book build's output (`specboard build --json`): one
// JSON object per line, {level, file, line, message}, file in the
// repository, and with --requests the place fields placer gives. Each
// error and warning is a finding.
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
    const f = { tool: 'book build', level: m.level, file: m.file ?? null, line: m.line ?? null, message: String(m.message ?? '') }
    for (const k of PLACE) if (m[k] != null) f[k] = m[k]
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

let toolingModule = null
// tooling is the request tooling Check runs in process: {check, requestYml}
// (requests/check.js) and overlay (requests/overlay.js).
export const tooling = () => (toolingModule ??= Promise.all([
  import(pathToFileURL(join(BOOKBUILD, 'requests', 'check.js')).href),
  import(pathToFileURL(join(BOOKBUILD, 'requests', 'overlay.js')).href),
]).then(([{ check, requestYml }, { overlay }]) => ({ check, requestYml, overlay })))

// memo is f, called once for each argument.
const memo = (f) => {
  const seen = new Map()
  return (x) => {
    if (!seen.has(x)) seen.set(x, f(x))
    return seen.get(x)
  }
}

// inWorker runs the request tooling for a request in the check worker
// (check-worker.js), which spawn starts with its workerData (sea/main.js's
// starts the bundled one): ({wt, id}) returns {overlay, check}, promises
// of what it posts. A worker that doesn't start, or still runs after
// timeout ms, fails both.
export function inWorker (spawn = (workerData) => new Worker(new URL('./check-worker.js', import.meta.url), { workerData }), { timeout = TIMEOUT } = {}) {
  return (data) => {
    const out = {}
    const settle = {}
    for (const of of ['overlay', 'check']) out[of] = new Promise((resolve, reject) => { settle[of] = { resolve, reject } })
    // A promise already settled stays as it was.
    const end = (err) => { for (const of of ['overlay', 'check']) settle[of].reject(err) }
    let w
    try {
      w = spawn(data)
    } catch (err) {
      end(new Error(`the check worker did not start: ${err.message}`))
      return out
    }
    const timer = setTimeout(() => {
      end(new Error(`the check worker took longer than ${Math.round(timeout / 1000)} s`))
      w.terminate()
    }, timeout)
    w.on('message', (m) => {
      if (m.error !== undefined) settle[m.of].reject(new Error(m.error))
      else for (const of of ['overlay', 'check']) if (of in m) settle[of].resolve(m[of])
    })
    w.on('error', end)
    w.on('exit', (code) => {
      clearTimeout(timer)
      end(new Error(`the check worker exited (${code})`))
    })
    return out
  }
}

// check runs every tool in the request's worktree and returns its
// findings, those with a place first, by page and line. tools runs the
// request tooling (inWorker's), and load loads it here, for requestYml.
export async function check ({ root, id, exec = run, build: buildCmd = null, tools = inWorker(), load = tooling, log = () => {} }) {
  const wt = requests.worktree(root, id)
  const cfg = await requests.configOf(root, id)
  const read = async (file) => readFile(join(wt, file), 'utf8').catch(() => null)
  const findings = []
  const failed = (tool, message) => findings.push({ tool, level: 'error', file: null, line: null, message })
  // A folder an earlier Check left (the server stopped during Vale).
  await sweep(wt)

  // The request check, and the request applied, for its pages and the
  // places, off the main thread; the build and the audit start meanwhile.
  const t = tools({ wt, id })
  const requestCheck = t.check.then((found) => { findings.push(...requestFindings(found, id)) }, (err) => failed('request check', `just request check failed: ${err.message}`))
  const applied = t.overlay.then(async (o) => {
    const { requestYml } = await load()
    const place = placer(o, { source: (file) => { try { return readFileSync(join(wt, file), 'utf8') } catch { return null } }, yml: memo((req) => requestYml(wt, req)) })
    // The request's text: the pages it changes and adds, not the navs.
    const mine = o.changes.get(id) ?? { changed: [], added: [] }
    const pages = [...mine.changed, ...mine.added].filter((p) => p.endsWith('.md') && posix.basename(p) !== 'nav.md' && o.pages.has(p)).sort()
    return { o, place, pages }
  }).catch((err) => {
    failed('check', `applying ${id}: ${err.message}`)
    return { o: null, place: null, pages: [] }
  })

  const [bookbuild, ...pre] = buildCmd ?? [process.execPath, SPECBOARD_JS, 'build']
  // The books with the request applied: their messages at their places.
  const build = async () => {
    const r = await exec(bookbuild, [...pre, '--root', wt, '--requests', id, '--cache', join(root, 'manual', 'build', 'diagrams'), '--json'], { cwd: wt })
    const got = parseBuild(r.stdout)
    if (r.code !== 0 && !got.some((f) => f.level === 'error')) failed('book build', `the books' build failed: ${tail(r.stderr || r.stdout)}`)
    findings.push(...got)
  }
  // Vale skips metafore/requests/: the request's pages, applied, go to a
  // folder in their book for it (CHECK_DIR), which the books' build, the
  // whiteboard, the audit and checkpoints skip.
  const vale = async () => {
    const { o, place, pages } = await applied
    if (!cfg.checks.vale || !pages.length) return
    const folder = `${CHECK_DIR}${randomBytes(4).toString('hex')}`
    const temps = new Map() // the page's path in the folder → the page
    for (const p of pages) {
      const cut = p.indexOf('/')
      temps.set(`${BOOKS}/${p.slice(0, cut)}/${folder}/${p.slice(cut + 1)}`, p)
    }
    try {
      for (const [file, p] of temps) {
        await mkdir(dirname(join(wt, file)), { recursive: true })
        await writeFile(join(wt, file), o.pages.get(p))
      }
      const [cmd, args] = command(wt, cfg.checks.vale)
      const r = await exec(cmd, [...args, ...temps.keys()], { cwd: wt })
      const got = parseVale(r.stdout)
      if (r.code !== 0 && !got.length) failed('vale', `just vale failed: ${tail(r.stderr || r.stdout)}`)
      for (const f of got) {
        const p = temps.get(f.file)
        if (!p) {
          findings.push(f)
          continue
        }
        const at = place(p, f.line, o.pages.get(p), { column: f.column })
        // The column is the applied line's, which a slot's line indents.
        const { column, ...rest } = f
        findings.push({ ...rest, ...at, ...(at.slot === undefined && { column }) })
      }
    } finally {
      for (const book of new Set(pages.map((p) => p.slice(0, p.indexOf('/'))))) await rm(join(wt, BOOKS, book, folder), { recursive: true, force: true })
    }
  }
  const audit = async () => {
    if (!cfg.checks.audit) return
    const a = cfg.checks.audit
    const r = await exec('python3', [join(wt, AUDIT), ...auditArgs({ ...a, exclude: [...(a.exclude ?? []), `*${CHECK_DIR}*`] })], { cwd: wt })
    const got = await parseAudit(r.stdout, { read, path: a.path })
    if (r.code > 1 || (r.code !== 0 && !got.some((f) => f.level === 'error'))) failed('docs audit', `the audit failed: ${tail(r.stderr || r.stdout)}`)
    // Its warnings are advisory: only those on the request's pages show.
    const own = new Set((await applied).pages.map((p) => `${BOOKS}/${p}`))
    findings.push(...got.filter((f) => f.level === 'error' || own.has(f.file)))
  }
  const guard = (tool, f) => f().catch((err) => failed(tool, err.message))
  await Promise.all([guard('book build', build), guard('vale', vale), guard('docs audit', audit), requestCheck])
  // A finding at a line of a page in the books has its page and place too.
  for (const f of findings) {
    if (f.page || f.line == null || !f.file?.startsWith(`${BOOKS}/`) || !f.file.endsWith('.md')) continue
    const text = await read(f.file)
    if (text == null) continue
    f.page = f.file
    f.place = `p:${lineStart(text, f.line)}`
  }
  return dedupe(findings)
}

// sweep removes the folders Check writes for Vale (CHECK_DIR) from the
// worktree's books.
async function sweep (wt) {
  for (const book of await readdir(join(wt, BOOKS), { withFileTypes: true }).catch(() => [])) {
    if (!book.isDirectory()) continue
    for (const e of await readdir(join(wt, BOOKS, book.name)).catch(() => [])) {
      if (e.startsWith(CHECK_DIR)) await rm(join(wt, BOOKS, book.name, e), { recursive: true, force: true })
    }
  }
}

// The order of findings at the same line.
const TOOLS = ['request check', 'book build', 'vale', 'docs audit', 'check']

// dedupe drops a finding reported twice, and sorts them: by page (or file,
// for one on no page), line and tool, those with no line after the page's
// others and those with no file last.
export function dedupe (findings) {
  const seen = new Map()
  const out = []
  for (const f of findings) {
    const key = [f.tool, f.file, f.line, f.page, f.message].join('\u0000')
    if (seen.has(key)) continue
    const copy = { ...f }
    seen.set(key, copy)
    out.push(copy)
  }
  const at = (f) => f.page ?? f.file ?? ''
  // A finding in a slot's text sorts at the page's line the change is at.
  const line = (f) => f.pageLine ?? f.line ?? Number.MAX_SAFE_INTEGER
  return out.sort((a, b) => (a.file == null) - (b.file == null) || at(a).localeCompare(at(b)) || line(a) - line(b) || (a.slotLine ?? 0) - (b.slotLine ?? 0) || TOOLS.indexOf(a.tool) - TOOLS.indexOf(b.tool))
}

// mount adds the routes: POST runs Check on a request (or joins the one
// running), GET is its last result: {running, at, findings}.
export function mount (app) {
  const results = new Map() // request id → {running, at, findings}
  const running = new Map() // request id → Promise
  const exec = app.options.check?.exec ?? run
  const tools = app.options.check?.worker ? inWorker(app.options.check.worker) : inWorker()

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
        const findings = await check({ root: app.root, id, exec, tools, build: app.options.check?.build, log: app.log })
        results.set(id, { at: Date.now(), findings })
      })().finally(() => running.delete(id))
      running.set(id, p)
    }
    await running.get(id)
    return { running: false, ...results.get(id) }
  })
  app.events.on('request-closed', ({ id }) => results.delete(id))
}
