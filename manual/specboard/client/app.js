// The screen: the topic picker, the page tree of both books, the editor, and
// the preview column. Co-editing, marks, preview, Check, comments and
// checkpoints build on it (see the server's modules).
import { basicSetup } from 'codemirror'
import { EditorState } from '@codemirror/state'
import { EditorView, keymap } from '@codemirror/view'
import { asciidoc } from './asciidoc.js'

const $ = (id) => document.getElementById(id)
function el (tag, props = {}, ...kids) {
  const node = Object.assign(document.createElement(tag), props)
  node.append(...kids)
  return node
}
const NEW_TOPIC = '\u0000new'

const state = { topic: null, books: [], file: null, saved: '', saving: null, timer: null, tab: 'page' }

async function api (method, path, body) {
  const res = await fetch(path, {
    method,
    headers: body ? { 'content-type': 'application/json' } : {},
    body: body ? JSON.stringify(body) : undefined,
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
      : el('input', { name: f.name, placeholder: f.placeholder || '', required: true, ...(f.pattern && { pattern: f.pattern }) })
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

// --- the editor

const view = new EditorView({ parent: $('editor') })

function editorState (text) {
  return EditorState.create({
    doc: text,
    extensions: [
      basicSetup,
      asciidoc(),
      EditorView.lineWrapping,
      keymap.of([{ key: 'Mod-s', preventDefault: true, run: () => { save(); return true } }]),
      EditorView.updateListener.of((u) => { if (u.docChanged) edited() }),
    ],
  })
}

function status (text) { $('status').textContent = text }

function edited () {
  status('editing…')
  clearTimeout(state.timer)
  state.timer = setTimeout(save, 500)
}

// save writes the open page when it differs from what was last saved.
async function save () {
  clearTimeout(state.timer)
  if (!state.file) return
  const text = view.state.doc.toString()
  if (text === state.saved) return
  const { file, topic } = state
  status('saving…')
  try {
    await (state.saving = api('PUT', `/api/topics/${encodeURIComponent(topic)}/page?file=${encodeURIComponent(file)}`, { text }))
    if (state.file === file) state.saved = text
    status('saved')
    $('saved').textContent = `Saved ${new Date().toLocaleTimeString()}`
  } catch (err) {
    status('not saved')
    toast(`Saving ${file}: ${err.message}`)
  } finally {
    state.saving = null
  }
}

async function openPage (file) {
  await save()
  if (!file) {
    state.file = null
    state.saved = ''
    view.setState(editorState(''))
    $('path').textContent = 'No page open'
    $('remove').disabled = true
    status('')
    paintTree()
    paintPreview()
    return
  }
  const page = await api('GET', topicPath(`/page?file=${encodeURIComponent(file)}`))
  state.file = file
  state.saved = page.text
  view.setState(editorState(page.text))
  $('path').textContent = file
  $('remove').disabled = false
  status('saved')
  paintTree()
  paintPreview()
}

// --- the page tree

function paintTree () {
  const tree = $('tree')
  if (!state.topic) {
    tree.replaceChildren(el('p', { className: 'empty', textContent: 'Open or start a topic.' }))
    return
  }
  const out = []
  for (const b of state.books) {
    out.push(el('h4', { textContent: b.title }))
    for (const it of b.items) {
      if (it.heading) { out.push(el('h5', { textContent: it.heading })); continue }
      const name = (it.module === 'ROOT' ? '' : `${it.module}:`) + it.path
      const a = el('a', { className: it.file === state.file ? 'on' : '', title: it.label || name, onclick: () => openPage(it.file).catch((e) => toast(e.message)) },
        name, el('span', { className: 'f', textContent: it.flag || '' }))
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
}

function newPage () {
  const books = state.books.map((b) => b.book)
  const modulesOf = (book) => state.books.find((b) => b.book === book)?.modules || []
  form('New page', 'Create', [
    { name: 'book', label: 'Book', options: books, onchange: (book, box) => box.querySelector('[name=module]').replaceChildren(...modulesOf(book).map((m) => el('option', { value: m, textContent: m }))) },
    { name: 'module', label: 'Module', options: modulesOf(books[0]) },
    { name: 'path', label: 'Path in the module\'s pages/', placeholder: 'dir/name.adoc', pattern: '[a-z0-9][a-z0-9_./\\-]*\\.adoc' },
    { name: 'title', label: 'Title', placeholder: 'The page\'s title' },
  ], async (v) => {
    await save()
    const out = await api('POST', topicPath('/pages'), v)
    await loadTree()
    await openPage(out.file)
    toast(`Created ${out.file} and added it to the nav`)
  })
}

$('remove').onclick = async () => {
  const file = state.file
  if (!file || !confirm(`Remove ${file} and its nav entry?`)) return
  try {
    await save()
    await api('DELETE', topicPath(`/page?file=${encodeURIComponent(file)}`))
    state.file = null
    await loadTree()
    await openPage(null)
    toast(`Removed ${file}`)
  } catch (err) {
    toast(err.message)
  }
}

// --- the preview column: Page, Changes, and the open page's module's
// prototypes. The preview module fills in Page and Changes.

function tabs () {
  const out = [{ id: 'page', label: 'Page' }, { id: 'changes', label: 'Changes' }]
  const [book, , module] = (state.file || '').split('/')
  const files = state.books.find((b) => b.book === book)?.attachments[module] || []
  for (const f of files) out.push({ id: `${book}/modules/${module}/attachments/${f}`, label: f })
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
  pane.classList.toggle('frame', state.tab !== 'page' && state.tab !== 'changes')
  if (state.tab === 'page') pane.replaceChildren(state.file ? 'The page\'s preview shows here.' : '')
  else if (state.tab === 'changes') pane.replaceChildren(state.topic ? 'This topic\'s changes show here.' : '')
  else pane.replaceChildren(el('iframe', { src: `/files/${encodeURIComponent(state.topic)}/${state.tab}`, title: state.tab }))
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
  state.file = null
  await loadTree()
  await openPage(null)
}

$('topic').onchange = async () => {
  const v = $('topic').value
  if (v !== NEW_TOPIC) {
    await save()
    await loadTopics(v)
    return
  }
  $('topic').value = state.topic ?? ''
  form('New topic', 'Start', [
    { name: 'topic', label: 'Name (its change id)', placeholder: 'a-name', pattern: '[a-z0-9\\-]+' },
    { name: 'title', label: 'Title', placeholder: 'What it changes' },
  ], async (v) => {
    await save()
    const t = await api('POST', '/api/topics', v)
    await loadTopics(t.topic)
    toast(`${t.reopened ? 'Reopened' : 'Started'} ${t.topic} on ${t.branch}`)
  })
}

$('close').onclick = async () => {
  const topic = state.topic
  if (!topic || !confirm(`Close ${topic}? Its worktree goes; its branch stays.`)) return
  await save()
  try {
    await api('POST', `/api/topics/${encodeURIComponent(topic)}/close`, {})
  } catch (err) {
    if (err.status !== 409 || !confirm(`${err.message}. Close anyway and lose them?`)) return toast(err.message)
    await api('POST', `/api/topics/${encodeURIComponent(topic)}/close`, { force: true })
  }
  await loadTopics(null)
  toast(`Closed ${topic}`)
}

window.addEventListener('beforeunload', (e) => {
  if (state.file && view.state.doc.toString() !== state.saved) { save(); e.preventDefault() }
})

api('GET', '/api/me').then((me) => { $('me').textContent = me.name })
loadTopics().catch((err) => toast(err.message))
