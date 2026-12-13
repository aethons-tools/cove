// catalog(dir, {ref}): reads a Markdown book (markdown-books.md, "The
// layout") from the working tree, or from git ref without checking it out
// (book-build.md, "The catalog").
import { execFileSync } from 'node:child_process'
import fs from 'node:fs'
import { posix } from 'node:path'
import path from 'node:path'
import YAML from 'yaml'
import { headings, parsePage, text, walk } from './lib/tree.js'

// A file of the book that the site publishes is in a folder of one of these names.
const FILE_FOLDERS = /(^|\/)(images|attachments)\//
// A book.yml's label: empty, or a prefix ending in / with nothing that a
// district's glob reads as a pattern (metafore-map.md, "Globs").
const LABEL = /^(?:[^\s*?[\\]+\/)?$/
// The Changes page, which the site step places (book-build.md, "The catalog").
const CHANGES = 'changes.md'

// catalog returns
//   {book: {name, title, label, nav, internal_areas, exclude},
//    pages: Map<path, {text, front, id, title}>,
//    files: Map<path, {read(): Buffer}>,
//    nav: [{file, area, items: [{title, path?, url?, items}]}],
//    messages: [{level, code?, file, line, message}]}
// with paths relative to dir, `/`-separated. It throws when it can't read the
// book; the error has `missing` when the book isn't there (dir has no
// book.yml, or there is no ref), not when it is there but can't be read.
export function catalog (dir, { ref } = {}) {
  if (!ref && !fs.existsSync(dir)) throw missing(`${dir}: no such folder`)
  const source = ref ? gitSource(dir, ref) : treeSource(dir)
  const messages = []
  if (!source.has('book.yml')) throw missing(`${dir}${ref ? ` at ${ref}` : ''}: no book.yml`)
  const yml = YAML.parse(source.text('book.yml')) ?? {}
  const book = {
    name: yml.name,
    title: yml.title,
    // The prefix of its pages' labels in a ticket's page: label
    // (protophor-plugin.md, "A page's label").
    label: yml.label ?? '',
    nav: yml.nav ?? ['nav.md'],
    internal_areas: folders(yml.internal_areas),
    exclude: folders(yml.exclude)
  }
  for (const field of ['name', 'title']) {
    if (typeof book[field] !== 'string') messages.push({ level: 'error', file: 'book.yml', line: 1, message: `book.yml has no ${field}` })
  }
  if (typeof book.label !== 'string' || !LABEL.test(book.label)) {
    messages.push({ level: 'error', code: 'bad-label', file: 'book.yml', line: 1, message: 'book.yml\'s label is not a prefix of labels, ending in / with no space, *, ?, [ or \\, such as arch/' })
    book.label = ''
  }
  const pages = new Map()
  const files = new Map()
  for (const p of source.paths) {
    if (excluded(book, p)) continue
    if (isPage(book, p)) {
      const text = source.text(p)
      const { front, title } = readPage(text)
      pages.set(p, { text, front, id: typeof front.id === 'string' ? front.id : p.replace(/\.md$/, ''), title })
    } else if (FILE_FOLDERS.test(p)) {
      files.set(p, { read: () => source.read(p) })
    }
  }

  const nav = []
  const listed = new Set()
  for (const file of book.nav) {
    if (!source.has(file)) {
      messages.push({ level: 'error', file: 'book.yml', line: 1, message: `nav file that isn't there: ${file}` })
      continue
    }
    const area = posix.dirname(file) === '.' ? '' : posix.dirname(file)
    nav.push({ file, area, items: readNav(source.text(file), file, pages, listed, messages) })
  }
  for (const p of pages.keys()) {
    if (!listed.has(p) && p !== CHANGES) {
      messages.push({ level: 'warning', file: p, line: 1, message: 'no nav.md lists this page' })
    }
  }
  return { book, pages, files, nav, messages }
}

const missing = (message) => Object.assign(new Error(message), { missing: true })

// excluded says whether a path is in one of the book's exclude folders, and
// isPage whether it is a page of the book: Markdown, not excluded, and not a
// nav file.
const excluded = (book, p) => book.exclude.some((ex) => p.startsWith(`${ex}/`))
export const isPage = (book, p) => p.endsWith('.md') && !excluded(book, p) && !book.nav.includes(p) && posix.basename(p) !== 'nav.md'

// folders returns a book.yml list of folders without their trailing slashes.
const folders = (list) => (list ?? []).map((f) => String(f).replace(/\/+$/, ''))

// hidden says whether a path is in a dot folder or is a dot file, which a book
// doesn't have.
const hidden = (p) => p.split('/').some((s) => s.startsWith('.'))

// readPage returns a page's front matter ({} when it has none or it isn't a
// valid mapping: frontmatter.js reports that) and its title.
export function readPage (text) {
  const tree = parsePage(text)
  let front = {}
  if (tree.children[0]?.type === 'yaml') {
    try {
      const v = YAML.parse(tree.children[0].value)
      if (v && typeof v === 'object' && !Array.isArray(v)) front = v
    } catch {}
  }
  return { front, title: headings(tree).title }
}

// readNav reads a nav.md: a nested bullet list whose items are each a link to
// a page or plain text heading the items under it. It leaves out an item that
// shows nothing: blank, or, once its sub-items are read, one with no title,
// link or sub-items left.
function readNav (source, file, pages, listed, messages) {
  const tree = parsePage(source)
  const items = (list) => list.children.filter((li) => !blank(li)).map((li) => {
    const head = li.children.find((c) => c.type === 'paragraph')
    const sub = li.children.find((c) => c.type === 'list')
    const item = { title: head ? text(head).trim() : '', items: sub ? items(sub) : [] }
    let link
    if (head) walk(head, (n) => { link ??= n.type === 'link' ? n : undefined })
    if (link && /^([a-z][a-z0-9+.-]*:|\/)/i.test(link.url)) {
      item.url = link.url
    } else if (link) {
      const target = posix.normalize(posix.join(posix.dirname(file), link.url.split('#')[0]))
      if (pages.has(target)) {
        item.path = target
        listed.add(target)
        if (!item.title) item.title = pages.get(target).title ?? target
      } else {
        messages.push({ level: 'error', file, line: link.position.start.line, message: `nav entry for a page that isn't there: ${link.url}` })
      }
    }
    return item
  }).filter((item) => item.title || item.path || item.url || item.items.length)
  const list = tree.children.find((c) => c.type === 'list')
  return list ? items(list) : []
}

// blank says whether a list item shows nothing: it holds no sub-list and no
// text or link beside `mf-insert` anchors. The as-is text drops inserts
// (plugins/requests.js), so an item of inserts only is blank until its request
// is applied; an applied `:mf-change` with empty slot text leaves its item
// blank. An item whose head is inserts only but that holds a sub-list stays,
// with an empty head, so its sub-items still show, if any are left.
const isInsert = (n) => n.name === 'mf-insert' && (n.type === 'leafDirective' || n.type === 'textDirective')
const blank = (li) => li.children.every((c) => isInsert(c) ||
  (c.type === 'paragraph' && c.children.every((t) => isInsert(t) || (t.type === 'text' && !t.value.trim()))))

// treeSource reads the book from the working tree, skipping dot folders and
// files.
function treeSource (dir) {
  const paths = []
  const scan = (rel) => {
    for (const e of fs.readdirSync(path.join(dir, rel), { withFileTypes: true })) {
      const p = rel ? `${rel}/${e.name}` : e.name
      if (hidden(p)) continue
      if (e.isDirectory()) scan(p)
      else if (e.isFile()) paths.push(p)
    }
  }
  scan('')
  paths.sort()
  const set = new Set(paths)
  const read = (p) => fs.readFileSync(path.join(dir, p))
  return { paths, has: (p) => set.has(p), read, text: (p) => read(p).toString('utf8') }
}

// gitSource reads the book from git ref (`git ls-tree` and `git cat-file`), in
// one cat-file call for the book's text files and one for each other file read,
// skipping dot folders and files. dir need not exist in the working tree: git
// runs in its nearest folder that does.
function gitSource (dir, ref) {
  let at = path.resolve(dir)
  while (!fs.existsSync(at)) at = path.dirname(at)
  const root = execFileSync('git', ['rev-parse', '--show-toplevel'], { cwd: at }).toString('utf8').trim()
  const book = path.relative(root, path.join(fs.realpathSync(at), path.relative(at, path.resolve(dir))))
    .split(path.sep).join('/')
  const prefix = book ? `${book}/` : ''
  const git = (args, input) => execFileSync('git', args, { cwd: root, input, maxBuffer: 1 << 30 })
  try {
    git(['rev-parse', '--verify', '--quiet', `${ref}^{commit}`])
  } catch {
    throw missing(`${dir}: no branch or commit ${ref}`)
  }
  const blobs = new Map()
  for (const line of git(['ls-tree', '-r', '-z', '--full-tree', ref, '--', prefix || '.']).toString('utf8').split('\0')) {
    const m = /^\d+ blob ([0-9a-f]+)\t(.+)$/.exec(line)
    if (m && m[2].startsWith(prefix) && !hidden(m[2].slice(prefix.length))) blobs.set(m[2].slice(prefix.length), m[1])
  }
  const paths = [...blobs.keys()].sort()
  const texts = new Map()
  const wanted = paths.filter((p) => p.endsWith('.md') || p === 'book.yml')
  if (wanted.length) {
    const out = git(['cat-file', '--batch'], wanted.map((p) => blobs.get(p)).join('\n') + '\n')
    let pos = 0
    for (const p of wanted) {
      const nl = out.indexOf(10, pos)
      const size = Number(out.subarray(pos, nl).toString().split(' ')[2])
      texts.set(p, out.subarray(nl + 1, nl + 1 + size).toString('utf8'))
      pos = nl + 1 + size + 1
    }
  }
  const read = (p) => texts.has(p) ? Buffer.from(texts.get(p), 'utf8') : git(['cat-file', 'blob', blobs.get(p)])
  return { paths, has: (p) => blobs.has(p), read, text: (p) => texts.get(p) ?? read(p).toString('utf8') }
}
