// The screen: the topic picker, the page tree of both books, the editor, and
// the preview column. Co-editing, marks, Check, comments and checkpoints
// build on it (see the server's modules).
import { basicSetup } from 'codemirror'
import { Compartment, EditorState, RangeSet, StateEffect, StateField } from '@codemirror/state'
import { Decoration, EditorView, GutterMarker, gutter } from '@codemirror/view'
import * as decoding from 'lib0/decoding'
import { yCollab, ySyncAnnotation } from 'y-codemirror.next'
import { WebsocketProvider } from 'y-websocket'
import * as Y from 'yjs'
import { asciidoc } from './asciidoc.js'
import { markdown } from './markdown.js'

const $ = (id) => document.getElementById(id)
function el (tag, props = {}, ...kids) {
  const node = Object.assign(document.createElement(tag), props)
  node.append(...kids)
  return node
}
const NEW_TOPIC = '\u0000new'
// The server's own sync messages and close code (src/cosync.js).
const MESSAGE_EPOCH = 100
const MESSAGE_SAVED = 101
const CLOSE_REMOVED = 4404
const CLOSE_CLOSED = 4410

const state = { topic: null, me: 'unknown', books: [], changes: null, changesTimer: null, file: null, tab: 'page', rendering: null, again: false, diagramTimer: null, diagrams: [], edits: 0, shown: null, hash: null, comments: [], active: null, commentTimer: null, check: { running: false, at: null, findings: [] }, goto: null }

async function api (method, path, body) {
  const raw = body instanceof ArrayBuffer
  const res = await fetch(path, {
    method,
    headers: body && !raw ? { 'content-type': 'application/json' } : {},
    body: raw ? body : body ? JSON.stringify(body) : undefined,
  })
  const out = await res.json().catch(() => ({}))
  if (!res.ok) throw Object.assign(new Error(out.error || res.statusText), { status: res.status })
  return out
}
const topicPath = (rest) => `/api/topics/${encodeURIComponent(state.topic)}${rest}`

function toast (msg) {
  const t = $('toast')
  t.textContent = msg
  t.style.display = 'block'
  clearTimeout(toast.h)
  toast.h = setTimeout(() => { t.style.display = 'none' }, 4000)
}

// form asks for fields in the modal; submit gets their values and may throw
// to show an error and keep the modal open.
function form (title, ok, fields, submit) {
  $('mtitle').textContent = title
  $('mok').textContent = ok
  $('merr').textContent = ''
  const box = $('mfields')
  box.replaceChildren(...fields.map((f) => {
    const input = f.options
      ? el('select', { name: f.name }, ...f.options.map((o) => el('option', { value: o, textContent: o })))
      : f.multiline
        ? el('textarea', { name: f.name, placeholder: f.placeholder || '', required: true })
        : el('input', { name: f.name, placeholder: f.placeholder || '', required: !f.optional, ...(f.pattern && { pattern: f.pattern }) })
    if (f.onchange) input.addEventListener('change', () => f.onchange(input.value, box))
    return el('label', { textContent: f.label }, input)
  }))
  $('modal').classList.add('on')
  box.querySelector('input,select')?.focus()
  $('mform').onsubmit = async (e) => {
    e.preventDefault()
    const values = Object.fromEntries(new FormData($('mform')))
    try {
      await submit(values)
      $('modal').classList.remove('on')
    } catch (err) {
      $('merr').textContent = err.message
    }
  }
}
$('mcancel').onclick = () => $('modal').classList.remove('on')

// --- the editor: the open page's Yjs document, synced with the server
// (src/cosync.js) and bound to CodeMirror with everyone's cursor.

const view = new EditorView({ parent: $('editor') })
const COLORS = ['#e8590c', '#2f9e44', '#9c36b5', '#1971c2', '#c2255c', '#0c8599', '#f08c00', '#5f3dc4']
function colorOf (name) {
  let h = 0
  for (const c of name) h = (h * 31 + c.codePointAt(0)) >>> 0
  return COLORS[h % COLORS.length]
}

function status (text) { $('status').textContent = text }

// session is the open page's connection: its document and provider.
let session = null

function closeSession () {
  $('comment').disabled = true
  if (!session) return
  // Nothing typed from now on would reach the server.
  if (session.synced) view.dispatch({ effects: session.lock() })
  session.provider.destroy()
  session.doc.destroy()
  session = null
  paintPeople()
}

// connect opens the page's document and shows it in the editor once synced,
// with the cursor at `at`.
function connect (topic, file, at = 0) {
  closeSession()
  const doc = new Y.Doc()
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
  const room = [topic, ...file.split('/')].map(encodeURIComponent).join('/')
  const provider = new WebsocketProvider(`${proto}//${location.host}/sync`, room, doc, { disableBc: true })
  // Offline, the editor is read-only: typing the server never saw could be
  // lost when the page loads again.
  const writable = new Compartment()
  const online = (on) => EditorState.readOnly.of(!on)
  const s = { topic, file, doc, provider, epoch: null, lock: () => writable.reconfigure(online(false)) }
  session = s
  // A server that restarted, or let the page go, has a new copy of it:
  // start over from that rather than merge this one back in.
  provider.messageHandlers[MESSAGE_EPOCH] = (_, decoder) => {
    const epoch = decoding.readVarString(decoder)
    if (s.epoch && s.epoch !== epoch && session === s) {
      // Close at once, before the next message syncs the old copy.
      const head = view.state.selection.main.head
      closeSession()
      toast(`${file} reloaded from the server`)
      setTimeout(() => { if (!session && state.file === file) connect(topic, file, head) })
    }
    s.epoch = epoch
  }
  // The server wrote the page: the checkpoint line shows what is pending.
  provider.messageHandlers[MESSAGE_SAVED] = (_, decoder) => {
    decoding.readVarString(decoder)
    if (session === s) loadCheckpoint()
  }
  provider.on('status', ({ status: st }) => {
    if (session !== s) return
    status(st === 'connected' ? 'live' : 'offline')
    if (s.synced) view.dispatch({ effects: writable.reconfigure(online(st === 'connected')) })
  })
  provider.on('connection-close', (e) => {
    if (session !== s) return
    if (e?.code === CLOSE_REMOVED) {
      toast(`${file} was removed`)
      loadTree().then(() => openPage(null)).catch((err) => toast(err.message))
    } else if (e?.code === CLOSE_CLOSED) {
      toast(`${topic} was closed`)
      loadTopics(null).catch((err) => toast(err.message))
    }
  })
  const user = { name: state.me, color: colorOf(state.me), colorLight: colorOf(state.me) + '33' }
  provider.awareness.setLocalStateField('user', user)
  provider.awareness.on('change', () => { if (session === s) paintPeople() })
  status('connecting…')
  view.setState(EditorState.create({ doc: '', extensions: [EditorState.readOnly.of(true)] }))
  const text = doc.getText('text')
  provider.on('sync', function synced (ok) {
    if (!ok || session !== s) return
    provider.off('sync', synced)
    view.setState(EditorState.create({
      doc: text.toString(),
      selection: { anchor: Math.min(at, text.length) },
      extensions: [
        basicSetup,
        file.endsWith('.md') ? markdown() : asciidoc(),
        EditorView.lineWrapping,
        yCollab(text, provider.awareness),
        writable.of(online(provider.wsconnected)),
        EditorView.updateListener.of((u) => {
          if (u.docChanged) edited(u.transactions.some((tr) => tr.docChanged && !tr.annotation(ySyncAnnotation)))
        }),
        EditorView.domEventHandlers({ drop: dropImages, paste: dropImages }),
        commentMarks,
        checkMarks,
      ],
    }))
    s.synced = true
    $('comment').disabled = false
    loadComments()
    // setState keeps the last page's scroll.
    if (!at) view.scrollDOM.scrollTop = 0
    paintFindings()
    if (state.goto) goLine(state.goto)
    state.goto = null
    preview()
  })
}

// paintPeople shows who else has the page open.
function paintPeople () {
  const others = []
  if (session) {
    for (const [id, st] of session.provider.awareness.getStates()) {
      if (id !== session.doc.clientID && st.user) others.push(st.user)
    }
  }
  $('people').replaceChildren(...others.map((u) => {
    const chip = el('span', { className: 'chip', textContent: u.name })
    chip.style.background = u.color
    return chip
  }))
}

// edited follows an edit, anyone's: the preview renders it. Only one typed
// here lets go of a link's place on the page.
function edited (local) {
  state.edits++
  if (local) state.hash = null
  preview()
  clearTimeout(state.commentTimer)
  state.commentTimer = setTimeout(paintComments, 300)
  // The server marks the change 1 s after the last edit.
  clearTimeout(state.changesTimer)
  state.changesTimer = setTimeout(loadChanges, 1500)
}

// openPage opens file in the editor, at its top or at line; hash names a
// place on the page for the preview to show (a link's fragment).
async function openPage (file, { hash = null, line = null } = {}) {
  state.file = file
  state.hash = null
  state.goto = line
  state.comments = []
  state.active = null
  paintComments()
  if (!file) {
    closeSession()
    view.setState(EditorState.create({ doc: '' }))
    $('path').textContent = 'No page open'
    $('remove').disabled = true
    status('')
  } else {
    connect(state.topic, file)
    state.hash = hash
    $('path').textContent = file
    $('remove').disabled = false
    state.diagrams = []
    state.shown = null
  }
  paintTree()
  paintPreview()
  paintFindings()
}

// --- the page tree

// A page's change flag: new, changed or removed in the topic (src/marks.js).
const FLAGS = { new: { glyph: '+', title: 'new' }, changed: { glyph: '\u25cf', title: 'changed' }, removed: { glyph: '\u2212', title: 'removed' } }

// treeLink is a page's text and tooltip in the tree: its label as the book's
// nav shows it (src/books.js), or its file name for a removed page, and its
// module:path (an AsciiDoc page's) or its path in the book (a Markdown
// page's). It stands alone: test/tree.test.js runs it outside the browser.
function treeLink (it) {
  return { text: it.label || it.path.split('/').pop().replace(/\.(adoc|md)$/, ''), name: it.module ? `${it.module}:${it.path}` : it.path }
}

function paintTree () {
  const tree = $('tree')
  if (!state.topic) {
    tree.replaceChildren(el('p', { className: 'empty', textContent: 'Open or start a topic.' }))
    return
  }
  const out = []
  for (const b of state.books) {
    out.push(el('h4', { textContent: b.title }))
    // A book that doesn't load (its book.yml, say) has no pages, and why.
    if (b.error) out.push(el('p', { className: 'empty', textContent: b.error }))
    for (const it of b.items) {
      if (it.heading) { out.push(el('h5', { textContent: it.heading })); continue }
      const { text, name } = treeLink(it)
      const flag = FLAGS[it.flag] || { glyph: '', title: '' }
      const a = it.removed
        ? el('a', { className: 'gone', title: `${name}: removed in this topic` }, text, el('span', { className: 'f', textContent: flag.glyph }))
        : el('a', { className: it.file === state.file ? 'on' : '', title: name + (flag.title ? ` (${flag.title})` : ''), onclick: () => openPage(it.file).catch((e) => toast(e.message)) },
          text, el('span', { className: 'f', textContent: flag.glyph }))
      a.style.paddingLeft = `${14 + 8 * it.depth}px`
      out.push(a)
    }
  }
  out.push(el('span', { className: 'new', textContent: '+ New page', onclick: newPage }))
  tree.replaceChildren(...out)
}

async function loadTree () {
  state.books = state.topic ? (await api('GET', topicPath('/tree'))).books : []
  paintTree()
  paintTabs()
  loadChanges()
}

// loadChanges reads the topic's changes: the tree's flags, the removed
// pages, and the change sites the Changes tab lists.
async function loadChanges () {
  const topic = state.topic
  if (!topic) {
    state.changes = null
    return paintTabs()
  }
  const c = await api('GET', topicPath('/changes')).catch(() => null)
  if (!c || state.topic !== topic) return
  state.changes = c
  let removedChanged = false
  for (const b of state.books) {
    const gone = c.removed.filter((f) => f.startsWith(b.book + '/'))
    const had = b.items.filter((it) => it.removed).map((it) => it.file)
    if (gone.join() !== had.join()) removedChanged = true
    for (const it of b.items) if (it.file && !it.removed) it.flag = c.pages[it.file] ?? null
  }
  // A page removed or back: the tree lists it under Removed, or not.
  if (removedChanged) return loadTree()
  paintTree()
  paintTabs()
  if (state.tab === 'changes') paintPreview()
}
setInterval(loadChanges, 5000)

// newPage asks for a new page's book, its module (an AsciiDoc book's) or
// area (a Markdown book's: '' is the book's top folder), path and title.
function newPage () {
  const books = state.books.map((b) => b.book)
  const bookOf = (book) => state.books.find((b) => b.book === book)
  const kinds = {
    asciidoc: { where: 'Module', path: 'Path in the module\'s pages/', placeholder: 'dir/name.adoc', pattern: '[a-z0-9][a-z0-9_./\\-]*\\.adoc' },
    markdown: { where: 'Area', path: 'Path in the area', placeholder: 'dir/name.md', pattern: '[A-Za-z0-9][A-Za-z0-9_./\\-]*\\.md' },
  }
  const kindOf = (book) => kinds[bookOf(book)?.kind] ?? kinds.asciidoc
  const places = (book) => (bookOf(book)?.kind === 'markdown' ? bookOf(book).areas : bookOf(book)?.modules || [])
    .map((m) => el('option', { value: m, textContent: m || '(top folder)' }))
  // fit shows the book's kind of place and path.
  const fit = (book, box) => {
    const k = kindOf(book)
    const where = box.querySelector('[name=module]')
    where.replaceChildren(...places(book))
    where.parentElement.firstChild.textContent = k.where
    const path = box.querySelector('[name=path]')
    path.parentElement.firstChild.textContent = k.path
    Object.assign(path, { placeholder: k.placeholder, pattern: k.pattern })
  }
  form('New page', 'Create', [
    { name: 'book', label: 'Book', options: books, onchange: fit },
    { name: 'module', label: 'Module', options: [] },
    { name: 'path', label: 'Path', placeholder: '' },
    { name: 'title', label: 'Title', placeholder: 'The page\'s title' },
  ], async (v) => {
    const out = await api('POST', topicPath('/pages'), bookOf(v.book)?.kind === 'markdown' ? { book: v.book, area: v.module, path: v.path, title: v.title } : v)
    await loadTree()
    await openPage(out.file)
    toast(`Created ${out.file} and added it to the nav`)
  })
  fit(books[0], $('mfields'))
}

$('remove').onclick = async () => {
  const file = state.file
  if (!file || !confirm(`Remove ${file} and its nav entry?`)) return
  closeSession()
  try {
    await api('DELETE', topicPath(`/page?file=${encodeURIComponent(file)}`))
    state.file = null
    await loadTree()
    await openPage(null)
    toast(`Removed ${file}`)
  } catch (err) {
    toast(err.message)
    if (state.file === file) connect(state.topic, file)
  }
}

// --- the preview column: Page (the open page rendered in the team site's
// styles, in the frame), Changes, and the open page's module's prototypes.

const frame = $('frame')
const frameReady = new Promise((resolve) => {
  if (frame.contentDocument?.getElementById('doc')) resolve()
  else frame.addEventListener('load', resolve, { once: true })
})

// tabs are the preview's tabs: Page, Changes, and the prototypes beside the
// open page (its module's attachments/, or the attachments/ folder in a
// Markdown page's folder).
function tabs () {
  const n = state.changes ? state.changes.sites.length + state.changes.removed.length : 0
  const out = [{ id: 'page', label: 'Page' }, { id: 'changes', label: n ? `Changes (${n})` : 'Changes' }]
  const file = state.file || ''
  const b = state.books.find((b) => file.startsWith(b.book + '/'))
  if (!b) return out
  const rest = file.slice(b.book.length + 1)
  const dir = b.kind === 'markdown'
    ? rest.includes('/') ? rest.slice(0, rest.lastIndexOf('/')) : ''
    : rest.split('/')[1]
  const folder = b.kind === 'markdown' ? [b.book, ...(dir ? [dir] : []), 'attachments'].join('/') : `${b.book}/modules/${dir}/attachments`
  for (const f of b.attachments[dir] || []) out.push({ id: `${folder}/${f}`, label: f })
  return out
}

function paintTabs () {
  const all = tabs()
  if (!all.some((t) => t.id === state.tab)) state.tab = 'page'
  $('tabs').replaceChildren(...all.map((t) => el('button', { type: 'button', className: t.id === state.tab ? 'on' : '', textContent: t.label, onclick: () => { state.tab = t.id; paintTabs(); paintPreview() } })))
}

function paintPreview () {
  paintTabs()
  const pane = $('pane')
  const other = $('other')
  pane.classList.toggle('page', state.tab === 'page')
  pane.classList.toggle('frame', state.tab !== 'page' && state.tab !== 'changes')
  if (state.tab === 'page') {
    if (!state.file) paintPage(null)
  } else if (state.tab === 'changes') {
    other.replaceChildren(...paintChanges())
  } else {
    other.replaceChildren(el('iframe', { src: `/files/${encodeURIComponent(state.topic)}/${state.tab}`, title: state.tab }))
  }
}

// paintChanges lists the topic's change sites, in nav order, and its
// removed pages; a site opens its page at the site.
function paintChanges () {
  const c = state.changes
  if (!state.topic) return []
  if (!c || (!c.sites.length && !c.removed.length)) return [el('p', { textContent: 'No changes from goal yet.' })]
  const label = (file) => file.replace(/^(manual|docs)\/modules\/ROOT\/pages\//, '$1: ').replace(/^(manual|docs)\/modules\/([^/]+)\/pages\//, '$1: $2:')
  const out = [el('p', { className: 'sum', textContent: `${c.sites.length} change site${c.sites.length === 1 ? '' : 's'}${c.removed.length ? `, ${c.removed.length} removed page${c.removed.length === 1 ? '' : 's'}` : ''}` })]
  if (c.sites.length) {
    out.push(el('ol', { className: 'sites' }, ...c.sites.map((s) => el('li', {},
      el('a', { textContent: `${s.title || label(s.file)} #${s.n ?? ''}`, title: `${s.file}#${s.anchor}`, onclick: () => showSite(s) }),
      el('span', { className: 'what', textContent: ` ${label(s.file)}${s.change && s.change !== state.topic ? ` \u00b7 ${s.change === 'unmarked' ? 'not marked yet' : s.change}` : ''}` })))))
  }
  if (c.removed.length) {
    out.push(el('p', { className: 'sum', textContent: 'Removed pages' }), el('ul', {}, ...c.removed.map((f) => el('li', { textContent: label(f) }))))
  }
  return out
}

// showSite shows a change site in the Page tab.
async function showSite (s) {
  state.tab = 'page'
  if (s.file !== state.file) return openPage(s.file, { hash: s.anchor }).catch((err) => toast(err.message))
  paintPreview()
  const target = frame.contentDocument?.getElementById(s.anchor)
  if (target) {
    state.hash = s.anchor
    target.scrollIntoView({ block: 'center' })
  }
}

// MERMAID finds a diagram: an AsciiDoc [mermaid] block or a `mermaid` fence.
const MERMAID = /^(\[mermaid\b| {0,3}(`{3,}|~{3,})[ \t]*mermaid(\s|$))/m

// preview renders the open page as it is in the editor. One render runs at a
// time; edits during it render once it returns. A page with a Mermaid block
// renders its diagrams after 2 s with no edit, in a request of its own, so
// typing never waits for mmdc.
function preview () {
  if (!state.file) return
  if (state.rendering) {
    state.again = true
    return
  }
  const { topic, file, edits } = state
  const text = view.state.doc.toString()
  clearTimeout(state.diagramTimer)
  if (MERMAID.test(text)) state.diagramTimer = setTimeout(previewDiagrams, 2000)
  state.rendering = api('POST', `/api/topics/${encodeURIComponent(topic)}/render`, { file, text })
    .then((out) => {
      // Not over a render of the same text with its diagrams.
      if (state.topic !== topic || state.file !== file || (state.shown && state.shown.edits >= edits && state.shown.diagrams)) return
      return paintPage(out, edits)
    })
    .catch((err) => { if (state.topic === topic && state.file === file) $('issues').textContent = `The preview failed: ${err.message}` })
    .finally(() => {
      state.rendering = null
      if (state.again) {
        state.again = false
        preview()
      }
    })
}

// previewDiagrams renders the open page with its diagrams, and shows it only
// if nobody edited the page meanwhile.
function previewDiagrams () {
  const { topic, file, edits } = state
  if (!file) return
  api('POST', `/api/topics/${encodeURIComponent(topic)}/render`, { file, text: view.state.doc.toString(), diagrams: true })
    .then((out) => { if (state.topic === topic && state.file === file && state.edits === edits) return paintPage(out, edits) })
    .catch((err) => { if (state.topic === topic && state.file === file && state.edits === edits) $('issues').textContent = `The diagrams did not render: ${err.message}` })
}

// paintPage puts a render into the frame: its base is the page's URL, so its
// links and images resolve; each block's source line becomes data-line, for
// scrolling with the editor (a Markdown page's text has it already). A
// Markdown page shows in the book build's style sheet, an AsciiDoc page in
// the team site's. A diagram still a draft shows as it last rendered, until
// it renders again.
async function paintPage (out, edits) {
  await frameReady
  const doc = frame.contentDocument
  const article = doc.getElementById('doc')
  if (!out) {
    article.replaceChildren()
    $('issues').textContent = ''
    return
  }
  const md = out.kind === 'markdown'
  state.shown = { edits, diagrams: out.diagrams === 'rendered', url: out.url }
  for (const link of doc.querySelectorAll('link[data-kind]')) link.disabled = link.dataset.kind !== out.kind
  doc.body.className = md ? 'markdown' : 'asciidoc'
  doc.getElementById('base').href = `/site/${encodeURIComponent(state.topic)}${out.url}`
  article.innerHTML = (out.title && !md ? `<h1 id="page-title" class="page specboard-line-1">${out.title}</h1>` : '') + out.html
  for (const node of article.querySelectorAll('[class*="specboard-line-"]')) {
    const m = /\bspecboard-line-(\d+)\b/.exec(node.className)
    node.dataset.line = m[1]
    node.classList.remove(m[0])
  }
  if (md) {
    for (const code of article.querySelectorAll('pre > code.language-diagram')) code.parentElement.classList.add('specboard-diagram')
  }
  const drafts = [...article.querySelectorAll('.specboard-diagram')]
  if (out.diagrams === 'rendered') {
    state.diagrams = md
      ? [...article.querySelectorAll('img[src*="_diagrams/"]')].map((img) => (img.closest('p, figure') ?? img).outerHTML)
      : [...article.querySelectorAll('.imageblock img[src*="/_diagrams/"]')].map((img) => img.closest('.imageblock').outerHTML)
  } else {
    drafts.forEach((d, i) => {
      if (!state.diagrams[i]) return
      const t = doc.createElement('template')
      t.innerHTML = state.diagrams[i]
      const last = t.content.firstElementChild
      last.dataset.line = d.dataset.line ?? d.querySelector('[data-line]')?.dataset.line ?? ''
      last.style.opacity = '.6'
      d.replaceWith(last)
    })
  }
  const issues = []
  if (out.unresolved) {
    issues.push(md
      ? `${out.unresolved} link${out.unresolved > 1 ? 's name' : ' names'} no page or section (in red).`
      : `${out.unresolved} xref${out.unresolved > 1 ? 's name' : ' names'} no page (in red).`)
  }
  if (out.diagrams !== 'draft' && out.diagrams !== 'rendered') issues.push(`The diagrams did not render: ${out.diagrams}`)
  $('issues').textContent = issues.join(' ')
  // A link from another page named a place on this one: the preview stays
  // there, through the diagrams' paint too, until any input to the editor
  // here (a co-editor's typing does not move it).
  // A place the page lacks is dropped, and the preview follows the editor.
  const target = state.hash && doc.getElementById(state.hash)
  if (target) {
    target.scrollIntoView()
  } else {
    state.hash = null
    followEditor()
  }
}

// followEditor scrolls the preview to the block at the top of the editor,
// between it and the next block in proportion to the lines.
function followEditor () {
  const win = frame.contentWindow
  const doc = frame.contentDocument
  if (!win || !doc || !state.file) return
  const top = view.lineBlockAtHeight(view.scrollDOM.scrollTop)
  const line = view.state.doc.lineAt(top.from).number
  if (line <= 1) return win.scrollTo(0, 0)
  const marks = [...doc.querySelectorAll('[data-line]')].map((n) => ({ line: +n.dataset.line, y: n.getBoundingClientRect().top + win.scrollY }))
  marks.sort((a, b) => a.line - b.line)
  let at = -1
  while (at + 1 < marks.length && marks[at + 1].line <= line) at++
  if (at < 0) return win.scrollTo(0, 0)
  const a = marks[at]
  const b = marks[at + 1]
  const y = b && b.line > a.line ? a.y + (b.y - a.y) * (line - a.line) / (b.line - a.line) : a.y
  win.scrollTo(0, Math.max(0, y - 8))
}
// The preview follows the editor's scroll, except while it shows a link's
// fragment: any input to the editor (wheel, pointer, key, touch) ends that.
view.scrollDOM.addEventListener('scroll', () => { if (!state.hash) requestAnimationFrame(followEditor) })
for (const e of ['wheel', 'pointerdown', 'keydown', 'touchmove']) {
  view.dom.addEventListener(e, () => {
    if (!state.hash) return
    state.hash = null
    requestAnimationFrame(followEditor)
  }, { passive: true })
}

// A link in the preview to a place on the page scrolls to it; one to another
// page opens that page in the editor; one to another site opens in a new tab.
frameReady.then(() => frame.contentDocument.addEventListener('click', async (e) => {
  const a = e.target.closest?.('a[href]')
  if (!a) return
  e.preventDefault()
  const url = new URL(a.href)
  const site = `/site/${encodeURIComponent(state.topic)}`
  if (url.origin !== location.origin) return window.open(url.href, '_blank', 'noopener')
  const hash = url.hash ? decodeURIComponent(url.hash.slice(1)) : null
  if (!url.pathname.startsWith(site + '/')) return
  const path = url.pathname.slice(site.length)
  if (path === state.shown?.url) {
    const target = hash && frame.contentDocument.getElementById(hash)
    if (target) {
      state.hash = hash
      target.scrollIntoView()
    }
    return
  }
  try {
    const { file } = await api('GET', topicPath(`/page-at?url=${encodeURIComponent(path)}`))
    if (!file) return window.open(url.href, '_blank', 'noopener')
    await openPage(file, { hash })
  } catch (err) {
    toast(err.message)
  }
}))

// dropImages saves the images dropped (or pasted) on the editor under the
// open page's module's images/ (the images/ folder beside a Markdown page)
// and adds an image:: line (a ![](images/<name>) line) for each after the
// line they landed on.
function dropImages (e, v) {
  const files = [...((e.dataTransfer || e.clipboardData)?.files || [])].filter((f) => f.type.startsWith('image/'))
  if (!files.length || !state.file) return false
  e.preventDefault()
  // Offline, the line would never reach the server.
  if (v.state.readOnly || !session?.synced) {
    toast('Offline: the image was not added')
    return true
  }
  const s = session
  // A drop lands where the pointer is; a paste, at the cursor.
  const at = e.type === 'drop' ? v.posAtCoords({ x: e.clientX, y: e.clientY }) : null
  const pos = at ?? v.state.selection.main.head
  const { topic, file } = state
  ;(async () => {
    const lines = []
    for (const f of files) {
      const out = await api('PUT', `/api/topics/${encodeURIComponent(topic)}/image?page=${encodeURIComponent(file)}&name=${encodeURIComponent(f.name || 'image.png')}`, await f.arrayBuffer())
      lines.push(file.endsWith('.md') ? `![](images/${out.name})` : `image::${out.name}[]`)
    }
    if (session !== s || view.state.readOnly) {
      toast(`Saved ${lines.join(', ')} under images/, but the editor went offline: add the line again`)
      return
    }
    const line = view.state.doc.lineAt(Math.min(pos, view.state.doc.length))
    const insert = (line.text.trim() ? '\n\n' : '') + lines.join('\n\n') + '\n'
    view.dispatch({ changes: { from: line.to, insert }, selection: { anchor: line.to + insert.length } })
    toast(`Saved ${lines.length === 1 ? lines[0].replace(/^image::|^!\[\]\(images\//, '').replace(/\[\]$|\)$/, '') : `${lines.length} images`} under images/`)
  })().catch((err) => toast(`The image was not saved: ${err.message}`))
  return true
}

// --- comments: anchored to the page's text with Yjs relative positions
// (src/comments.js), marked in the editor's margin and listed beside the
// preview.

const setComments = StateEffect.define()
class CommentMarker extends GutterMarker {
  constructor (c) {
    super()
    this.c = c
  }

  eq (other) { return other.c === this.c }
  toDOM () { return el('span', { textContent: '\u{1F4AC}', title: `${this.c.by}: ${this.c.text}` }) }
}
const commented = Decoration.line({ class: 'cm-commented' })
// commentMarks shows each open comment in the editor: a marker in the margin
// on its first line, and its lines tinted. Edits move them until the next
// paint places them from their anchors again.
const commentMarks = [
  StateField.define({
    create: () => ({ markers: RangeSet.empty, lines: Decoration.none }),
    update (v, tr) {
      for (const e of tr.effects) if (e.is(setComments)) return e.value
      return tr.docChanged ? { markers: v.markers.map(tr.changes), lines: v.lines.map(tr.changes) } : v
    },
    provide: (f) => EditorView.decorations.from(f, (v) => v.lines),
  }),
]
commentMarks.push(gutter({
  class: 'cm-comment-gutter',
  markers: (v) => v.state.field(commentMarks[0]).markers,
  domEventHandlers: {
    mousedown (v, block) {
      const line = v.state.doc.lineAt(block.from).number
      const c = state.comments.find((c) => !c.resolved && linesOf(c).from === line)
      if (c) showComment(c, { select: false })
      return !!c
    },
  },
}))

// linesOf is where comment c is in the editor now: from its anchors in the
// open document, or, anchored in another copy of it, the lines the server
// last saw it at.
function linesOf (c) {
  const doc = view.state.doc
  const s = session
  if (s?.synced && c.epoch === s.epoch) {
    const at = (json) => Y.createAbsolutePositionFromRelativePosition(Y.createRelativePositionFromJSON(json), s.doc)
    const start = at(c.start)
    const end = at(c.end)
    if (start && end && s.doc.getText('text').length === doc.length) {
      const from = doc.lineAt(start.index).number
      return { from, to: Math.max(from, doc.lineAt(end.index).number) }
    }
  }
  const from = Math.min(Math.max(1, c.from), doc.lines)
  return { from, to: Math.min(Math.max(from, c.to), doc.lines) }
}

async function loadComments () {
  const { topic, file } = state
  if (!topic || !file) return
  const out = await api('GET', topicPath(`/comments?file=${encodeURIComponent(file)}`)).catch(() => null)
  if (!out || state.topic !== topic || state.file !== file) return
  state.comments = out.comments
  paintComments()
}
setInterval(loadComments, 5000)

// paintComments places the open comments in the editor and lists them beside
// the preview, in the order of their lines.
function paintComments () {
  const open = state.comments.filter((c) => !c.resolved)
  const live = session?.synced && view.state.field(commentMarks[0], false)
  const placed = open.map((c) => ({ c, ...(live ? linesOf(c) : { from: c.from, to: c.to }) })).sort((a, b) => a.from - b.from)
  if (live) {
    const doc = view.state.doc
    const markers = []
    const lines = []
    for (const p of placed) {
      markers.push(new CommentMarker(p.c).range(doc.line(p.from).from))
      for (let n = p.from; n <= p.to; n++) lines.push(commented.range(doc.line(n).from))
    }
    view.dispatch({ effects: setComments.of({ markers: RangeSet.of(markers, true), lines: Decoration.set(lines, true) }) })
  }
  $('comments').replaceChildren(...placed.map(({ c, from, to }) => {
    const card = el('div', { className: 'cmt' + (c.id === state.active ? ' on' : ''), onclick: () => showComment(c) },
      el('div', { className: 'h', textContent: `${c.by} \u00b7 ${from === to ? `line ${from}` : `lines ${from}\u2013${to}`}` }), c.text,
      ...c.replies.map((r) => el('div', { className: 'r' }, el('div', { className: 'h', textContent: r.by }), r.text)),
      el('div', { className: 'acts' },
        el('a', { textContent: 'Reply', onclick: (e) => { e.stopPropagation(); replyTo(c) } }),
        el('a', { textContent: 'Resolve', onclick: (e) => { e.stopPropagation(); resolve(c) } })))
    card.dataset.id = c.id
    return card
  }))
}

// showComment brings comment c's card into view and, unless select is
// false, selects its lines in the editor.
function showComment (c, { select = true } = {}) {
  state.active = c.id
  if (select && session?.synced) {
    const { from, to } = linesOf(c)
    const doc = view.state.doc
    view.dispatch({ selection: { anchor: doc.line(from).from, head: doc.line(to).to }, scrollIntoView: true })
  }
  paintComments()
  $('comments').querySelector(`[data-id="${c.id}"]`)?.scrollIntoView({ block: 'nearest' })
}

// posted says where a comment or reply went.
function posted (out) {
  toast(out.error ? `Saved, but not posted to the conversation: ${out.error}` : 'Posted to the topic\'s conversation')
  return loadComments()
}

$('comment').onclick = () => {
  const s = session
  if (!s?.synced || view.state.readOnly) return toast('Offline: comment once the page is live')
  const doc = view.state.doc
  const sel = view.state.selection.main
  const first = doc.lineAt(sel.from)
  // A selection that ends at the start of a line ends on the line before.
  const last = doc.lineAt(sel.to > sel.from && doc.lineAt(sel.to).from === sel.to ? sel.to - 1 : sel.to)
  // Anchored now, so the lines follow edits while the comment is written.
  const text = s.doc.getText('text')
  const start = Y.relativePositionToJSON(Y.createRelativePositionFromTypeIndex(text, first.from))
  const end = Y.relativePositionToJSON(Y.createRelativePositionFromTypeIndex(text, last.to, -1))
  const lines = first.number === last.number ? `line ${first.number}` : `lines ${first.number}\u2013${last.number}`
  form(`Comment on ${lines}`, 'Comment', [{ name: 'text', label: 'Comment', multiline: true }], async (v) => {
    if (session !== s) throw new Error('The page reloaded: select the lines again')
    posted(await api('POST', topicPath('/comments'), { file: s.file, epoch: s.epoch, start, end, text: v.text }))
  })
}

function replyTo (c) {
  form(`Reply to ${c.by}`, 'Reply', [{ name: 'text', label: 'Reply', multiline: true }], async (v) => {
    posted(await api('POST', topicPath(`/comments/${encodeURIComponent(c.id)}/replies`), { text: v.text }))
  })
}

async function resolve (c) {
  try {
    await api('POST', topicPath(`/comments/${encodeURIComponent(c.id)}/resolve`), {})
    await loadComments()
  } catch (err) {
    toast(err.message)
  }
}

// --- Check: the books' build, Vale and the docs audit on the topic
// (src/check.js). Each finding shows in the list under the preview, and one
// on the open page in the editor's gutter at its line; edits move them until
// the next Check.

const setFindings = StateEffect.define()
class FindingMarker extends GutterMarker {
  constructor (fs) {
    super()
    this.fs = fs
  }

  eq (other) { return other.fs === this.fs }
  toDOM () {
    const level = this.fs.some((f) => f.level === 'error') ? 'error' : 'warning'
    return el('span', { className: level, textContent: '\u25b2', title: this.fs.map(describe).join('\n') })
  }
}
const checkMarks = [
  StateField.define({
    create: () => RangeSet.empty,
    update (v, tr) {
      for (const e of tr.effects) if (e.is(setFindings)) return e.value
      return tr.docChanged ? v.map(tr.changes) : v
    },
  }),
]
checkMarks.push(gutter({
  class: 'cm-check-gutter',
  markers: (v) => v.state.field(checkMarks[0]),
  domEventHandlers: {
    mousedown (v, block) {
      let shown = false
      v.state.field(checkMarks[0]).between(block.from, block.from, (from, to, m) => {
        showFindings(m.fs)
        shown = true
      })
      return shown
    },
  },
}))

const describe = (f) => `${f.tool}${f.against ? ` (against ${f.against})` : ''}: ${f.message}`

// goLine selects line n of the open page and scrolls to it.
function goLine (n) {
  const doc = view.state.doc
  const line = doc.line(Math.min(Math.max(1, n), doc.lines))
  view.dispatch({ selection: { anchor: line.from, head: line.to }, scrollIntoView: true })
  view.focus()
}

// paintFindings lists the last Check's findings and marks the open page's.
function paintFindings () {
  const { running, at, findings } = state.check
  if (session?.synced && view.state.field(checkMarks[0], false)) {
    const doc = view.state.doc
    const byLine = new Map()
    for (const f of findings) {
      if (f.file !== state.file || !f.line || f.line > doc.lines) continue
      if (!byLine.has(f.line)) byLine.set(f.line, [])
      byLine.get(f.line).push(f)
    }
    const markers = [...byLine].sort((a, b) => a[0] - b[0]).map(([n, fs]) => new FindingMarker(fs).range(doc.line(n).from))
    view.dispatch({ effects: setFindings.of(RangeSet.of(markers, true)) })
  }
  $('check').textContent = running ? 'Checking\u2026' : 'Check'
  $('check').disabled = !state.topic || running
  if (!at) return $('find').replaceChildren()
  const errors = findings.filter((f) => f.level === 'error').length
  const head = el('div', { className: 'head', textContent: findings.length
    ? `Check at ${new Date(at).toLocaleTimeString()}: ${errors} error${errors === 1 ? '' : 's'}, ${findings.length - errors} warning${findings.length - errors === 1 ? '' : 's'}`
    : `Check at ${new Date(at).toLocaleTimeString()}: no findings` })
  $('find').replaceChildren(head, ...findings.map((f) => {
    const where = f.file ? `${f.file}${f.line ? `:${f.line}` : ''}` : ''
    const row = el('div', { className: 'f' + (f.file ? '' : ' nofile'), onclick: () => goFinding(f) },
      el('span', { className: `lv ${f.level}`, textContent: f.level }),
      ...(where ? [el('span', { className: 'at', textContent: where })] : []),
      describe(f))
    row.finding = f
    return row
  }))
}

// showFindings highlights fs in the list.
function showFindings (fs) {
  let first = null
  for (const row of $('find').querySelectorAll('.f')) {
    const on = fs.includes(row.finding)
    row.classList.toggle('on', on)
    if (on && !first) first = row
  }
  first?.scrollIntoView({ block: 'nearest' })
}

// goFinding opens finding f's page at its line.
function goFinding (f) {
  if (!f.file || !/\/pages\/.+\.adoc$/.test(f.file)) return
  showFindings([f])
  if (f.file === state.file && session?.synced) {
    if (f.line) goLine(f.line)
    return
  }
  openPage(f.file, { line: f.line }).catch((err) => toast(err.message))
}

async function loadCheck () {
  const topic = state.topic
  const out = topic ? await api('GET', topicPath('/check')).catch(() => null) : { running: false, at: null, findings: [] }
  if (!out || state.topic !== topic) return
  state.check = out
  paintFindings()
}
// Someone else's Check shows too; this screen's own run shows when it ends.
setInterval(() => { if (!state.check.mine) loadCheck() }, 15000)

$('check').onclick = async () => {
  const topic = state.topic
  if (!topic) return
  state.check = { ...state.check, running: true, mine: true }
  paintFindings()
  try {
    const out = await api('POST', `/api/topics/${encodeURIComponent(topic)}/check`, {})
    if (state.topic === topic) state.check = out
  } catch (err) {
    toast(`Check failed: ${err.message}`)
    if (state.topic === topic) state.check = { ...state.check, running: false }
  }
  delete state.check.mine
  paintFindings()
}

// --- checkpoints and Propose

// loadCheckpoint shows the topic's last commit, or when its next
// checkpoint is due.
async function loadCheckpoint () {
  if (!state.topic) { $('saved').textContent = ''; return }
  const c = await api('GET', topicPath('/checkpoint')).catch(() => null)
  if (!c) return
  const mins = Math.round((Date.now() - c.at) / 60000)
  const next = c.due && new Date(c.due).toLocaleTimeString()
  $('saved').textContent = c.tidying
    ? 'Tidying · checkpoints paused'
    : c.error
      ? `Checkpoint failed${next ? ` · retry ${next}` : ''}`
      : c.due && (c.uncommitted || c.unpushed)
        ? `${c.uncommitted ? 'Uncommitted changes' : 'Not pushed'} · checkpoint ${next}`
        : `Checkpoint ${c.sha} · ${mins < 1 ? 'just now' : `${mins} min ago`}`
  // The reason, such as a merge to do by hand, shows on hover.
  $('saved').title = (!c.tidying && c.error) || ''
}
setInterval(loadCheckpoint, 15000)

$('propose').onclick = async () => {
  const topic = state.topic
  if (!topic) return
  try {
    const out = await api('POST', `/api/topics/${encodeURIComponent(topic)}/propose`, {})
    toast(`Posted “${out.text}” to ${out.to}: the session tidies the commits and opens the pull request into goal`)
  } catch (err) {
    toast(err.message)
  }
}

// --- topics

async function loadTopics (select) {
  const { topics } = await api('GET', '/api/topics')
  if (select !== undefined) state.topic = select
  if (!topics.some((t) => t.topic === state.topic)) state.topic = topics[0]?.topic ?? null
  $('topic').replaceChildren(
    ...topics.map((t) => el('option', { value: t.topic, textContent: `${t.topic}: ${t.title}`, selected: t.topic === state.topic })),
    el('option', { value: NEW_TOPIC, textContent: '+ New topic…' }),
  )
  $('close').disabled = !state.topic
  $('propose').disabled = !state.topic
  state.check = { running: false, at: null, findings: [] }
  loadCheckpoint()
  loadCheck()
  state.file = null
  await loadTree()
  await openPage(null)
}

$('topic').onchange = async () => {
  const v = $('topic').value
  if (v !== NEW_TOPIC) {
    await loadTopics(v)
    return
  }
  $('topic').value = state.topic ?? ''
  form('New topic', 'Start', [
    { name: 'topic', label: 'Name', placeholder: 'a-name', pattern: '[a-z0-9\\-]+' },
    { name: 'title', label: 'Title', placeholder: 'What it changes' },
    { name: 'change', label: 'Change id (optional)', placeholder: 'its name, or COV-123', pattern: '[A-Za-z0-9][A-Za-z0-9_\\-]*', optional: true },
  ], async (v) => {
    const t = await api('POST', '/api/topics', v)
    await loadTopics(t.topic)
    toast(`${t.reopened ? 'Reopened' : 'Started'} ${t.topic} on ${t.branch}`)
  })
}

$('close').onclick = async () => {
  const topic = state.topic
  if (!topic || !confirm(`Close ${topic}? Its worktree goes; its branch stays.`)) return
  const file = state.file
  closeSession()
  try {
    await api('POST', `/api/topics/${encodeURIComponent(topic)}/close`, {})
  } catch (err) {
    if (err.status !== 409 || !confirm(`${err.message}. Close anyway and lose them?`)) {
      if (file && state.file === file) connect(topic, file)
      return toast(err.message)
    }
    await api('POST', `/api/topics/${encodeURIComponent(topic)}/close`, { force: true })
  }
  await loadTopics(null)
  toast(`Closed ${topic}`)
}

api('GET', '/api/me')
  .then((me) => {
    state.me = me.name
    $('me').textContent = me.name
    $('me').style.background = colorOf(me.name)
  })
  .then(() => loadTopics())
  .catch((err) => toast(err.message))
