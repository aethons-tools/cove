// Books: the books in a worktree (specboard.yml's books; manual/ and docs/
// by default), each a Markdown book (a book.yml) or an AsciiDoc book on
// Antora (an antora.yml); their pages in nav order, and the page operations
// New page and Remove, which change the page and its nav (an area's nav.md,
// or a module's nav.adoc) together.
import { existsSync, readdirSync } from 'node:fs'
import { mkdir, readFile, readdir, unlink, writeFile } from 'node:fs/promises'
import { dirname, join, posix, relative, resolve, sep } from 'node:path'
import { parse } from 'yaml'
import { DEFAULTS } from './config.js'

export const BOOKS = DEFAULTS.books

const PAGE = /^[a-z0-9][a-z0-9_./-]*\.adoc$/
const MODULE = /^[A-Za-z0-9_-]+$/
const XREF = /^(\*+)\s+xref:(?:([A-Za-z0-9_-]+):)?([^[\s]+\.adoc)(?:#[^[]*)?\[(.*)\]\s*$/

// changesPage is an AsciiDoc book's Changes page (changes.adoc, in ROOT
// first), or null; markdownChangesPage is a Markdown book's (changes.md).
export function changesPage (wt, book) {
  const modules = join(wt, book, 'modules')
  if (!existsSync(modules)) return null
  const names = readdirSync(modules).sort((a, b) => (a === 'ROOT' ? -1 : b === 'ROOT' ? 1 : a.localeCompare(b)))
  for (const m of names) {
    const p = join(modules, m, 'pages', 'changes.adoc')
    if (existsSync(p)) return p
  }
  return null
}

export function markdownChangesPage (wt, book) {
  const p = join(wt, book, CHANGES_MD)
  return existsSync(join(wt, book, 'book.yml')) && existsSync(p) ? p : null
}

async function descriptor (wt, book) {
  const file = join(wt, book, 'antora.yml')
  if (!existsSync(file)) return null
  const d = parse(await readFile(file, 'utf8')) || {}
  return { book, name: d.name, title: d.title || d.name || book, nav: d.nav || [] }
}

async function pagesOf (dir, prefix = '') {
  let entries
  try {
    entries = await readdir(dir, { withFileTypes: true })
  } catch {
    return []
  }
  const out = []
  for (const e of entries) {
    if (e.isDirectory()) out.push(...await pagesOf(join(dir, e.name), prefix + e.name + '/'))
    else if (e.name.endsWith('.adoc')) out.push(prefix + e.name)
  }
  return out.sort()
}

// title is a page's document title (its `= ` line), or ''.
async function title (abs) {
  const text = await readFile(abs, 'utf8').catch(() => '')
  return /^= +(\S.*?)\s*$/m.exec(text)?.[1] ?? ''
}

// label is what the book's nav shows for a page: the nav entry's text, else
// the page's title, else its file name without .adoc.
async function label (wt, file, text = '') {
  return text || await title(join(wt, file)) || file.split('/').pop().replace(/\.adoc$/, '')
}

// tree is the books' pages in nav order. Each item is a nav heading
// ({heading}) or a page ({module, path, file, label, depth} in an AsciiDoc
// book, {area, path, file, label, depth} in a Markdown book, path being the
// page's path in the book); pages no nav lists follow, under "Not in nav".
// `flag` is the page's change flag (the marks module fills it in). Each book
// has its kind, markdown or asciidoc.
export async function tree (wt, names = BOOKS) {
  const books = []
  for (const book of names) {
    if (kindOf(wt, book) === 'markdown') {
      const b = await markdownTree(wt, book)
      if (b) books.push(b)
      continue
    }
    const d = await descriptor(wt, book)
    if (!d) continue
    const items = []
    const seen = new Set()
    for (const nav of d.nav) {
      const module = nav.split('/')[1]
      let text
      try {
        text = await readFile(join(wt, book, nav), 'utf8')
      } catch {
        continue
      }
      for (const line of text.split('\n')) {
        const m = XREF.exec(line)
        if (m) {
          const page = { module: m[2] || module, path: m[3] }
          const file = `${book}/modules/${page.module}/pages/${page.path}`
          if (seen.has(file) || !existsSync(join(wt, file))) continue
          seen.add(file)
          items.push({ ...page, file, label: await label(wt, file, m[4]), depth: m[1].length, flag: null })
        } else if (/^\.[^.\s]/.test(line)) {
          items.push({ heading: line.slice(1).trim() })
        }
      }
    }
    const rest = []
    const modules = await readdir(join(wt, book, 'modules')).catch(() => [])
    for (const module of modules.sort()) {
      for (const path of await pagesOf(join(wt, book, 'modules', module, 'pages'))) {
        const file = `${book}/modules/${module}/pages/${path}`
        if (!seen.has(file)) rest.push({ module, path, file, label: await label(wt, file), depth: 1, flag: null })
      }
    }
    if (rest.length) items.push({ heading: 'Not in nav' }, ...rest)
    const attachments = {}
    for (const module of modules) {
      const files = await readdir(join(wt, book, 'modules', module, 'attachments')).catch(() => [])
      const html = files.filter((f) => f.endsWith('.html')).sort()
      if (html.length) attachments[module] = html
    }
    books.push({ book, kind: 'asciidoc', name: d.name, title: d.title, modules: modules.sort(), items, attachments })
  }
  return books
}

// pageFile is the absolute path of a book file named by its worktree-relative
// path, refusing anything outside the books: a Markdown book's folder, or an
// AsciiDoc book's modules.
export function pageFile (wt, file, books = BOOKS) {
  const abs = resolve(wt, file)
  const rel = relative(wt, abs).split(sep)
  const book = books.find((b) => rel.slice(0, b.split('/').length).join('/') === b)
  const rest = book ? rel.slice(book.split('/').length) : []
  const markdown = book && kindOf(wt, book) === 'markdown'
  if (!book || rel.includes('..') || (markdown ? !rest.length : rest[0] !== 'modules' || rest.length < 3)) {
    throw new Error(`not a book file: ${file}`)
  }
  return abs
}

// header is a new page's header, by book: the manual's page attributes, the
// architecture book's metadata (docs-asciidoc.adoc), or just its title.
function header (name, module, path, title, today) {
  if (name === 'jam') {
    return `= ${title}\n:page-area: ${module}\n:page-id: ${module}/${path.replace(/\.adoc$/, '')}\n`
  }
  if (name === 'architecture') {
    return `= ${title}\n:summary: \n:read_when: \n:owns: \n:prereqs: \n:tier: leaf\n:updated: ${today}\n`
  }
  return `= ${title}\n`
}

function navOf (d, module) {
  return d.nav.find((n) => n.split('/')[1] === module) || `modules/${module}/nav.adoc`
}

// newPage creates the page with its header and lists it in its module's nav
// (an area's, in a Markdown book): after the last entry in the same
// directory, at its depth, or at the end.
export async function newPage (wt, { book, module, area, path, title }, { today = new Date().toISOString().slice(0, 10), books = BOOKS } = {}) {
  if (!books.includes(book)) throw new Error(`no book ${book}`)
  if (kindOf(wt, book) === 'markdown') return newMarkdownPage(wt, book, { area: area ?? module ?? '', path, title }, today)
  if (!MODULE.test(module || '')) throw new Error(`module ${JSON.stringify(module)}: not a module name`)
  if (!PAGE.test(path || '') || path.split('/').includes('..')) throw new Error(`path ${JSON.stringify(path)}: a page path like dir/name.adoc`)
  if (!title) throw new Error('a new page needs a title')
  const d = await descriptor(wt, book)
  if (!d) throw new Error(`no book ${book}`)
  if (!existsSync(join(wt, book, 'modules', module))) throw new Error(`${book} has no module ${module}`)
  const file = `${book}/modules/${module}/pages/${path}`
  const abs = join(wt, file)
  if (existsSync(abs)) throw new Error(`${file} exists`)
  await mkdir(dirname(abs), { recursive: true })
  await writeFile(abs, header(d.name, module, path, title, today) + '\n')

  const navFile = join(wt, book, navOf(d, module))
  const lines = existsSync(navFile) ? (await readFile(navFile, 'utf8')).replace(/\n+$/, '').split('\n') : []
  const dir = path.includes('/') ? path.slice(0, path.lastIndexOf('/') + 1) : ''
  let at = -1
  let depth = 1
  lines.forEach((line, i) => {
    const m = XREF.exec(line)
    if (!m || (m[2] && m[2] !== module)) return
    const p = m[3]
    if ((p.includes('/') ? p.slice(0, p.lastIndexOf('/') + 1) : '') === dir) {
      at = i
      depth = m[1].length
    }
  })
  const entry = `${'*'.repeat(depth)} xref:${path}[]`
  if (at < 0) {
    lines.push(entry)
  } else {
    // Skip the entry's children, so the new one is its sibling.
    let i = at + 1
    while (i < lines.length && (/^(\*+)\s/.exec(lines[i])?.[1].length || 0) > depth) i++
    lines.splice(i, 0, entry)
  }
  await writeFile(navFile, lines.join('\n') + '\n')
  return { file, touched: [file, `${book}/${navOf(d, module)}`] }
}

// removePage deletes the page and its nav entries; an entry's children move
// up a level. It returns the files it changed.
export async function removePage (wt, file, books = BOOKS) {
  const abs = pageFile(wt, file, books)
  file = relative(wt, abs).split(sep).join('/')
  const book = books.find((b) => file.startsWith(b + '/'))
  if (kindOf(wt, book) === 'markdown') return removeMarkdownPage(wt, book, file)
  const [, module, kind, ...rest] = file.slice(book.length + 1).split('/')
  if (kind !== 'pages') throw new Error(`not a page: ${file}`)
  const path = rest.join('/')
  if (!existsSync(abs)) throw new Error(`${file} does not exist`)
  await unlink(abs)
  const touched = [file]
  const d = await descriptor(wt, book)
  for (const nav of d?.nav || []) {
    const navFile = join(wt, book, nav)
    const navModule = nav.split('/')[1]
    let lines
    try {
      lines = (await readFile(navFile, 'utf8')).split('\n')
    } catch {
      continue
    }
    const out = []
    let parent = 0
    for (const line of lines) {
      const m = XREF.exec(line)
      const bullets = /^(\*+)\s/.exec(line)?.[1].length || 0
      if (m && (m[2] || navModule) === module && m[3] === path) {
        parent = bullets
        continue
      }
      if (parent && bullets > parent) {
        out.push(line.slice(1))
        continue
      }
      parent = 0
      out.push(line)
    }
    if (out.length !== lines.length || out.some((l, i) => l !== lines[i])) {
      await writeFile(navFile, out.join('\n'))
      touched.push(`${book}/${nav}`)
    }
  }
  return touched
}

// --- Markdown books (a folder with a book.yml: markdown-books.adoc): areas
// with a nav.md each, a nested bullet list of links to pages and plain-text
// headings.

const MD_PAGE = /^[A-Za-z0-9][A-Za-z0-9_./-]*\.md$/
const NAV_ITEM = /^( *)([-*+])\s+(.*)$/
const NAV_LINK = /\[((?:[^\]\\]|\\.)*)\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)/
// The Changes page, which tops the tree as the team build tops the nav.
const CHANGES_MD = 'changes.md'

// kindOf is a book folder's kind: markdown (book.yml), asciidoc (antora.yml),
// or null.
export function kindOf (wt, book) {
  if (existsSync(join(wt, book, 'book.yml'))) return 'markdown'
  if (existsSync(join(wt, book, 'antora.yml'))) return 'asciidoc'
  return null
}

// bookYml is a Markdown book's book.yml, with its areas: the folders its nav
// files are in ('' for the book's top folder).
async function bookYml (wt, book) {
  let d
  try {
    d = parse(await readFile(join(wt, book, 'book.yml'), 'utf8')) || {}
  } catch {
    return null
  }
  const nav = (Array.isArray(d.nav) ? d.nav : ['nav.md']).map(String)
  const exclude = (d.exclude || []).map((f) => String(f).replace(/\/+$/, ''))
  return { book, name: d.name, title: d.title || d.name || book, nav, exclude, areas: nav.map(areaOf) }
}

const areaOf = (nav) => posix.dirname(nav) === '.' ? '' : posix.dirname(nav)
const indentOf = (line) => /^ */.exec(line)[0].length

// navItems reads a nav.md's lines: each list item with its line, indent,
// marker, text, and the book path its link names (relative to the nav file's
// folder), if it links to a page.
function navItems (lines, area) {
  const out = []
  lines.forEach((line, i) => {
    const m = NAV_ITEM.exec(line)
    if (!m) return
    const link = NAV_LINK.exec(m[3])
    let target = null
    if (link && !/^([a-z][a-z0-9+.-]*:|\/|#)/i.test(link[2])) {
      let url = link[2].split('#')[0]
      try { url = decodeURI(url) } catch {}
      target = posix.normalize(posix.join(area, url))
    }
    const text = (link ? link[1] : m[3]).replace(/\\(.)/g, '$1').replace(/`/g, '').trim()
    out.push({ i, indent: m[1].length, marker: m[2], text, target, link: !!link })
  })
  return out
}

// markdownTitle is a Markdown page's title: its first level-1 heading, past
// its front matter and outside fences; or ''.
function markdownTitle (text) {
  const lines = text.split('\n')
  let i = 0
  if (lines[0]?.trimEnd() === '---') {
    for (i = 1; i < lines.length && !/^(---|\.\.\.)\s*$/.test(lines[i]); i++);
    i++
  }
  let fence = null
  for (; i < lines.length; i++) {
    const f = /^ {0,3}(`{3,}|~{3,})/.exec(lines[i])
    if (fence) {
      if (f && f[1][0] === fence[0] && f[1].length >= fence.length) fence = null
    } else if (f) {
      fence = f[1]
    } else {
      const h = /^ {0,3}#[ \t]+(.*?)(?:[ \t]+#+)?[ \t]*$/.exec(lines[i])
      if (h) return h[1].replace(/`/g, '')
    }
  }
  return ''
}

// bookFiles lists a Markdown book's files, relative to it, skipping dot
// folders and files and the folders book.yml excludes.
async function bookFiles (dir, exclude, prefix = '') {
  let entries
  try {
    entries = await readdir(join(dir, prefix), { withFileTypes: true })
  } catch {
    return []
  }
  const out = []
  for (const e of entries) {
    const p = prefix + e.name
    if (e.name.startsWith('.') || exclude.includes(p)) continue
    if (e.isDirectory()) out.push(...await bookFiles(dir, exclude, p + '/'))
    else if (e.isFile()) out.push(p)
  }
  return out.sort()
}

const isPage = (p) => p.endsWith('.md') && posix.basename(p) !== 'nav.md' && !/(^|\/)(images|attachments)\//.test(p)

// markdownTree is a Markdown book's entry in tree(): its Changes page first,
// then its nav files' pages in nav order (a plain-text item is a heading; a
// page's depth counts only the pages above it), then the pages no nav lists.
async function markdownTree (wt, book) {
  const d = await bookYml(wt, book)
  if (!d) return null
  const dir = join(wt, book)
  const files = await bookFiles(dir, d.exclude)
  const pages = new Set(files.filter(isPage))
  const label = async (path, text = '') => text || markdownTitle(await readFile(join(dir, path), 'utf8').catch(() => '')) || posix.basename(path, '.md')
  const page = async (path, depth, text) => ({ area: areaOfPage(d, path), path, file: `${book}/${path}`, label: await label(path, text), depth, flag: null })
  const items = []
  const seen = new Set()
  if (pages.has(CHANGES_MD)) {
    seen.add(CHANGES_MD)
    items.push(await page(CHANGES_MD, 1))
  }
  for (const nav of d.nav) {
    let text
    try {
      text = await readFile(join(dir, nav), 'utf8')
    } catch {
      continue
    }
    const stack = [] // the open items above: {indent, page}
    for (const it of navItems(text.split('\n'), areaOf(nav))) {
      while (stack.length && stack[stack.length - 1].indent >= it.indent) stack.pop()
      const isLink = it.target != null
      stack.push({ indent: it.indent, page: isLink })
      if (!isLink) {
        if (!it.link) items.push({ heading: it.text })
        continue
      }
      if (seen.has(it.target) || !pages.has(it.target)) continue
      seen.add(it.target)
      items.push(await page(it.target, stack.filter((s) => s.page).length, it.text))
    }
  }
  const rest = []
  for (const p of pages) if (!seen.has(p)) rest.push(await page(p, 1))
  if (rest.length) items.push({ heading: 'Not in nav' }, ...rest)
  // Prototypes: the .html files in each attachments/ folder, by the folder
  // its pages are in.
  const attachments = {}
  for (const f of files) {
    const m = /^(?:(.*)\/)?attachments\/([^/]+\.html)$/.exec(f)
    if (m) (attachments[m[1] ?? ''] ??= []).push(m[2])
  }
  return { book, kind: 'markdown', name: d.name, title: d.title, areas: d.areas, items, attachments }
}

// areaOfPage is the area a book path is in: the deepest area folder above it.
function areaOfPage (d, path) {
  return d.areas.filter((a) => a === '' || path.startsWith(a + '/')).sort((a, b) => b.length - a.length)[0] ?? ''
}

// markdownHeader is a new Markdown page's front matter and title, by book:
// the manual's id and conventions, the architecture book's metadata
// (markdown-books.adoc, "Front matter"), or empty front matter.
function markdownHeader (name, area, path, title, today) {
  let front = ''
  if (name === 'jam') front = `id: ${area || 'ROOT'}/${path.replace(/\.md$/, '')}\nconventions: []\n`
  if (name === 'architecture') front = `summary: \nread_when: \nowns: \nprereqs: \ntier: leaf\nupdated: ${today}\n`
  return `---\n${front}---\n# ${title}\n`
}

// newMarkdownPage creates a page of a Markdown book in an area and lists it
// in the area's nav.md: after the last entry for a page in the same folder,
// at its indent, or at the end.
async function newMarkdownPage (wt, book, { area = '', path, title }, today) {
  const d = await bookYml(wt, book)
  if (!d) throw new Error(`no book ${book}`)
  if (!d.areas.includes(area)) throw new Error(`${book} has no area ${JSON.stringify(area)}`)
  if (!MD_PAGE.test(path || '') || path.split('/').includes('..') || posix.basename(path) === 'nav.md') {
    throw new Error(`path ${JSON.stringify(path)}: a page path like dir/name.md`)
  }
  if (!title) throw new Error('a new page needs a title')
  const rel = area ? `${area}/${path}` : path
  const file = `${book}/${rel}`
  const abs = join(wt, file)
  if (existsSync(abs)) throw new Error(`${file} exists`)
  await mkdir(dirname(abs), { recursive: true })
  await writeFile(abs, markdownHeader(d.name, area, path, title, today))

  const nav = d.nav[d.areas.indexOf(area)]
  const navFile = join(wt, book, nav)
  const lines = existsSync(navFile) ? (await readFile(navFile, 'utf8')).replace(/\n+$/, '').split('\n') : []
  const items = navItems(lines, area)
  const folder = posix.dirname(rel)
  const last = items.filter((it) => it.target && posix.dirname(it.target) === folder).pop()
  if (!last) {
    lines.push(`${items[0]?.marker ?? '-'} [](${path})`)
  } else {
    // Skip the entry's children, so the new one is its sibling.
    let i = last.i + 1
    for (let j = i; j < lines.length; j++) {
      if (lines[j].trim() === '') continue
      if (indentOf(lines[j]) <= last.indent) break
      i = j + 1
    }
    lines.splice(i, 0, `${' '.repeat(last.indent)}${last.marker} [](${path})`)
  }
  await writeFile(navFile, lines.join('\n') + '\n')
  return { file, touched: [file, `${book}/${nav}`] }
}

// removeMarkdownPage deletes a Markdown book's page and its entries in the
// book's nav files; an entry's children move up a level.
async function removeMarkdownPage (wt, book, file) {
  const path = file.slice(book.length + 1)
  if (!isPage(path)) throw new Error(`not a page: ${file}`)
  const abs = join(wt, file)
  if (!existsSync(abs)) throw new Error(`${file} does not exist`)
  await unlink(abs)
  const touched = [file]
  const d = await bookYml(wt, book)
  for (const nav of d?.nav || []) {
    let lines
    try {
      lines = (await readFile(join(wt, book, nav), 'utf8')).split('\n')
    } catch {
      continue
    }
    let changed = false
    for (;;) {
      const it = navItems(lines, areaOf(nav)).find((it) => it.target === path)
      if (!it) break
      changed = true
      lines.splice(it.i, 1)
      // The children (deeper lines up to the next at the entry's indent or
      // less) lose the step between the entry and its first child.
      let step = null
      for (let j = it.i; j < lines.length; j++) {
        if (lines[j].trim() === '') continue
        const ind = indentOf(lines[j])
        if (ind <= it.indent) break
        step ??= ind - it.indent
        lines[j] = lines[j].slice(Math.min(step, ind))
      }
    }
    if (changed) {
      await writeFile(join(wt, book, nav), lines.join('\n'))
      touched.push(`${book}/${nav}`)
    }
  }
  return touched
}
