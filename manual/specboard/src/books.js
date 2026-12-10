// Books: the Antora books in a worktree (specboard.yml's books; manual/ and
// docs/ by default), their pages in nav order, and the page operations New page and Remove, which change
// the page and its module's nav.adoc together.
import { existsSync, readdirSync } from 'node:fs'
import { mkdir, readFile, readdir, unlink, writeFile } from 'node:fs/promises'
import { dirname, join, relative, resolve, sep } from 'node:path'
import { parse } from 'yaml'
import { DEFAULTS } from './config.js'

export const BOOKS = DEFAULTS.books

const PAGE = /^[a-z0-9][a-z0-9_./-]*\.adoc$/
const MODULE = /^[A-Za-z0-9_-]+$/
const XREF = /^(\*+)\s+xref:(?:([A-Za-z0-9_-]+):)?([^[\s]+\.adoc)(?:#[^[]*)?\[(.*)\]\s*$/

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
// ({heading}) or a page ({module, path, file, label, depth}); pages no nav
// lists follow, under "Not in nav". `flag` is the page's change flag (the
// marks module fills it in).
export async function tree (wt, names = BOOKS) {
  const books = []
  for (const book of names) {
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
    books.push({ book, name: d.name, title: d.title, modules: modules.sort(), items, attachments })
  }
  return books
}

// pageFile is the absolute path of a book file named by its worktree-relative
// path, refusing anything outside the books' modules.
export function pageFile (wt, file, books = BOOKS) {
  const abs = resolve(wt, file)
  const rel = relative(wt, abs).split(sep)
  const book = books.find((b) => rel.slice(0, b.split('/').length).join('/') === b)
  const rest = book ? rel.slice(book.split('/').length) : []
  if (!book || rest[0] !== 'modules' || rest.length < 3 || rel.includes('..')) {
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

// newPage creates the page with its header and lists it in its module's nav:
// after the last entry in the same directory, at its depth, or at the end.
export async function newPage (wt, { book, module, path, title }, { today = new Date().toISOString().slice(0, 10), books = BOOKS } = {}) {
  if (!books.includes(book)) throw new Error(`no book ${book}`)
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
