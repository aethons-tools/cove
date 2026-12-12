// The screen (manual-specboard.md, "The screen"): the request picker and
// bar, the books' page tree with the request applied, the open page
// rendered with the request applied and its changes marked, read-only, and
// the side: Check's findings, the Request tab and the prototypes beside the
// open page. Checkpoints and Check build on it (see the server's modules).
const $ = (id) => document.getElementById(id)
function el (tag, props = {}, ...kids) {
  const node = Object.assign(document.createElement(tag), props)
  node.append(...kids)
  return node
}
const NEW = '\u0000new'
const OPEN = '\u0000open'

const state = { id: null, me: 'unknown', books: [], changes: null, generation: null, file: null, tab: 'request', hash: null, shown: null, check: { running: false, at: null, findings: [] } }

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
const reqPath = (rest) => `/api/requests/${encodeURIComponent(state.id)}${rest}`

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
      ? el('select', { name: f.name }, ...f.options.map((o) => el('option', { value: o.value ?? o, textContent: o.label ?? o })))
      : el('input', { name: f.name, placeholder: f.placeholder || '', required: true, ...(f.pattern && { pattern: f.pattern }) })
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

const COLORS = ['#e8590c', '#2f9e44', '#9c36b5', '#1971c2', '#c2255c', '#0c8599', '#f08c00', '#5f3dc4']
function colorOf (name) {
  let h = 0
  for (const c of name) h = (h * 31 + c.codePointAt(0)) >>> 0
  return COLORS[h % COLORS.length]
}

// point tells the status page framing the board what a person points at
// (manual-specboard.md, "In the status page"): here, a page.
function point (page) {
  if (window.parent === window) return
  window.parent.postMessage({ type: 'jam-point', point: { request: state.id, page } }, '*')
}

// --- the page tree

// A page's flag: new, changed or removed by the request.
const FLAGS = { new: { glyph: '+', title: 'new' }, changed: { glyph: '●', title: 'changed' }, removed: { glyph: '−', title: 'removed' } }

// treeLink is a page's text and tooltip in the tree: its label as the book's
// nav shows it (src/books.js), else its file name, and its path in the book.
// It stands alone: test/tree.test.js runs it outside the browser.
function treeLink (it) {
  return { text: it.label || it.path.split('/').pop().replace(/\.md$/, ''), name: it.path }
}

function paintTree () {
  const tree = $('tree')
  if (!state.id) {
    tree.replaceChildren(el('p', { className: 'empty', textContent: 'Open or start a request.' }))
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
      const mark = el('span', { className: `f ${it.flag ?? ''}`, textContent: flag.glyph })
      const a = it.removed
        ? el('a', { className: 'gone', title: `${name}: removed by this request` }, text, mark)
        : el('a', { className: it.file === state.file ? 'on' : '', title: name + (flag.title ? ` (${flag.title})` : ''), onclick: () => { point(it.file); openPage(it.file) } }, text, mark)
      a.style.paddingLeft = `${14 + 8 * it.depth}px`
      out.push(a)
    }
  }
  tree.replaceChildren(...out)
}

// loadTree reads the request and the books with it applied; when the
// server read them again since, the open page renders again.
async function loadTree () {
  const id = state.id
  const out = id ? await api('GET', reqPath('/tree')).catch((err) => { toast(err.message); return null }) : null
  if (state.id !== id) return
  state.books = out?.books ?? []
  state.changes = out?.changes ?? null
  paintRequest(out)
  paintTree()
  paintSide()
  if (out && state.generation !== null && out.generation !== state.generation && state.file) render()
  state.generation = out?.generation ?? null
}
setInterval(loadTree, 5000)

// paintRequest shows the open request's title, changelog line and after.
function paintRequest (out) {
  $('rtitle').textContent = out ? `${state.id}: ${out.title}` : ''
  $('rchangelog').textContent = out?.changelog ?? ''
  const after = out ? Object.keys(out.titles).filter((r) => r !== state.id) : []
  $('after').textContent = after.length ? `after ${after.join(', ')}` : ''
}

// --- the page: rendered with the request applied, in the books' style
// sheet, in the frame.

const frame = $('frame')
const frameReady = new Promise((resolve) => {
  if (frame.contentDocument?.getElementById('doc')) resolve()
  else frame.addEventListener('load', resolve, { once: true })
})

// openPage shows file (its path under metafore/books/); hash names a place
// on the page to scroll to (a link's fragment).
async function openPage (file, { hash = null } = {}) {
  state.file = file
  state.hash = hash
  state.shown = null
  $('path').textContent = file || 'No page open'
  paintTree()
  paintSide()
  if (!file) return paintPage(null)
  await render()
}

// render renders the open page; a page with a Mermaid fence renders again
// with its diagrams once the draft shows.
async function render ({ diagrams = false } = {}) {
  const { id, file } = state
  try {
    const out = await api('POST', reqPath('/render'), { file, diagrams })
    if (state.id !== id || state.file !== file) return
    await paintPage(out)
    if (out.mermaid && !diagrams) render({ diagrams: true })
  } catch (err) {
    if (state.id === id && state.file === file) $('issues').textContent = `The page did not render: ${err.message}`
  }
}

// paintPage puts a render into the frame: its base is the page's URL, so its
// links and images resolve. Why the request renders as-is shows before the
// title.
async function paintPage (out) {
  await frameReady
  const doc = frame.contentDocument
  const article = doc.getElementById('doc')
  if (!out) {
    article.replaceChildren()
    $('issues').textContent = ''
    return
  }
  const scroll = state.shown === state.file ? frame.contentWindow.scrollY : 0
  state.shown = state.file
  doc.getElementById('base').href = `/site/${encodeURIComponent(state.id)}${out.url}`
  article.innerHTML = out.html
  for (const code of article.querySelectorAll('pre > code.language-diagram')) code.parentElement.classList.add('specboard-diagram')
  if (out.left) article.prepend(Object.assign(doc.createElement('p'), { className: 'specboard-left', textContent: out.left }))
  const issues = []
  if (out.unresolved) issues.push(`${out.unresolved} link${out.unresolved > 1 ? 's name' : ' names'} no page or section (in red).`)
  if (out.diagrams !== 'draft' && out.diagrams !== 'rendered') issues.push(`The diagrams did not render: ${out.diagrams}`)
  $('issues').textContent = issues.join(' ')
  const target = state.hash && doc.getElementById(state.hash)
  if (target) target.scrollIntoView()
  else frame.contentWindow.scrollTo(0, scroll)
}

// A link on the page to a place on it scrolls there; one to another page
// opens that page; one to another site opens in a new tab.
frameReady.then(() => frame.contentDocument.addEventListener('click', async (e) => {
  const a = e.target.closest?.('a[href]')
  if (!a) return
  e.preventDefault()
  const url = new URL(a.href)
  const site = `/site/${encodeURIComponent(state.id)}`
  if (url.origin !== location.origin) return window.open(url.href, '_blank', 'noopener')
  const hash = url.hash ? decodeURIComponent(url.hash.slice(1)) : null
  if (!url.pathname.startsWith(site + '/')) return
  try {
    const { file } = await api('GET', reqPath(`/page-at?url=${encodeURIComponent(url.pathname.slice(site.length))}`))
    if (!file) return window.open(url.href, '_blank', 'noopener')
    if (file === state.file) {
      const target = hash && frame.contentDocument.getElementById(hash)
      if (target) target.scrollIntoView()
      return
    }
    await openPage(file, { hash })
  } catch (err) {
    toast(err.message)
  }
}))

// --- the side: the Request tab, and the prototypes beside the open page
// (the .html files in the attachments/ folder in its folder).

function tabs () {
  const out = [{ id: 'request', label: 'Request' }]
  const file = state.file || ''
  const b = state.books.find((b) => file.startsWith(b.book + '/'))
  if (!b) return out
  const rest = file.slice(b.book.length + 1)
  const dir = rest.includes('/') ? rest.slice(0, rest.lastIndexOf('/')) : ''
  const folder = [b.book, ...(dir ? [dir] : []), 'attachments'].join('/')
  for (const f of b.attachments[dir] || []) out.push({ id: `${folder}/${f}`, label: f })
  return out
}

function paintSide () {
  const all = tabs()
  if (!all.some((t) => t.id === state.tab)) state.tab = 'request'
  $('tabs').replaceChildren(...all.map((t) => el('button', { type: 'button', className: t.id === state.tab ? 'on' : '', textContent: t.label, onclick: () => { state.tab = t.id; paintSide() } })))
  const side = $('side')
  side.classList.toggle('frame', state.tab !== 'request')
  if (state.tab !== 'request') {
    const src = `/files/${encodeURIComponent(state.id)}/${state.tab.split('/').map(encodeURIComponent).join('/')}`
    if (side.querySelector('iframe')?.getAttribute('src') !== src) side.replaceChildren(el('iframe', { src, title: state.tab }))
    return
  }
  side.replaceChildren(...paintChanges())
}

// paintChanges lists the pages the request changes, adds and removes, each
// a link to its page.
function paintChanges () {
  const c = state.changes
  if (!state.id) return []
  const pages = (c?.changed ?? []).filter((p) => !/(^|\/)nav\.md$/.test(p))
  if (!c || (!pages.length && !c.added.length && !c.removed.length)) return [el('p', { className: 'empty', textContent: 'The request changes no page yet.' })]
  const list = (title, files, link = true) => files.length
    ? [el('h5', { textContent: title }), el('ul', {}, ...files.map((f) => el('li', {}, link ? el('a', { textContent: f, onclick: () => openPage(f) }) : f)))]
    : []
  return [...list('Changes', pages), ...list('Adds', c.added), ...list('Removes', c.removed.map((r) => r.page), false)]
}

// --- Check: the books' build, Vale and the docs audit on the request
// (src/check.js), listed on the side.

const describe = (f) => `${f.tool}: ${f.message}`

// pageOf is the page under metafore/books/ a finding's file names, or null.
const pageOf = (file) => file?.startsWith('metafore/books/') && file.endsWith('.md') ? file.slice('metafore/books/'.length) : null

function paintFindings () {
  const { running, at, findings } = state.check
  $('check').textContent = running ? 'Checking…' : 'Check'
  $('check').disabled = !state.id || running
  if (!at) return $('find').replaceChildren()
  const errors = findings.filter((f) => f.level === 'error').length
  const head = el('div', { className: 'head', textContent: findings.length
    ? `Check at ${new Date(at).toLocaleTimeString()}: ${errors} error${errors === 1 ? '' : 's'}, ${findings.length - errors} warning${findings.length - errors === 1 ? '' : 's'}`
    : `Check at ${new Date(at).toLocaleTimeString()}: no findings` })
  $('find').replaceChildren(head, ...findings.map((f) => {
    const where = f.file ? `${f.file}${f.line ? `:${f.line}` : ''}` : ''
    const page = pageOf(f.file)
    return el('div', { className: 'f' + (page ? '' : ' nofile'), onclick: () => { if (page) openPage(page) } },
      el('span', { className: `lv ${f.level}`, textContent: f.level }),
      ...(where ? [el('span', { className: 'at', textContent: where })] : []),
      describe(f))
  }))
}

async function loadCheck () {
  const id = state.id
  const out = id ? await api('GET', reqPath('/check')).catch(() => null) : { running: false, at: null, findings: [] }
  if (!out || state.id !== id) return
  state.check = out
  paintFindings()
}
// Someone else's Check shows too; this screen's own run shows when it ends.
setInterval(() => { if (!state.check.mine) loadCheck() }, 15000)

$('check').onclick = async () => {
  const id = state.id
  if (!id) return
  state.check = { ...state.check, running: true, mine: true }
  paintFindings()
  try {
    const out = await api('POST', reqPath('/check'), {})
    if (state.id === id) state.check = out
  } catch (err) {
    toast(`Check failed: ${err.message}`)
    if (state.id === id) state.check = { ...state.check, running: false }
  }
  delete state.check.mine
  paintFindings()
}

// --- checkpoints

// loadCheckpoint shows the request's last checkpoint, or when its next one
// is due, and whether it has changes not committed or commits not pushed.
async function loadCheckpoint () {
  if (!state.id) { $('saved').textContent = ''; return }
  const c = await api('GET', reqPath('/checkpoint')).catch(() => null)
  if (!c) return
  const mins = Math.round((Date.now() - c.at) / 60000)
  const next = c.due && new Date(c.due).toLocaleTimeString()
  $('saved').textContent = c.tidying
    ? 'Tidying · checkpoints paused'
    : c.error
      ? `Checkpoint failed${next ? ` · retry ${next}` : ''}`
      : c.uncommitted || c.unpushed
        ? `${c.uncommitted ? 'Changes not committed' : 'Commits not pushed'}${next ? ` · checkpoint ${next}` : ''}`
        : `Checkpoint ${c.sha} · ${mins < 1 ? 'just now' : `${mins} min ago`}`
  // The reason, such as a merge to do by hand, shows on hover.
  $('saved').title = (!c.tidying && c.error) || ''
}
setInterval(loadCheckpoint, 15000)

// --- requests

async function loadRequests (select) {
  const { requests } = await api('GET', '/api/requests')
  if (select !== undefined) state.id = select
  if (!requests.some((r) => r.id === state.id)) state.id = requests[0]?.id ?? null
  $('request').replaceChildren(
    ...requests.map((r) => el('option', { value: r.id, textContent: `${r.id}: ${r.title}`, selected: r.id === state.id })),
    el('option', { value: NEW, textContent: '+ New request…' }),
    el('option', { value: OPEN, textContent: 'Open…' }),
  )
  $('close').disabled = !state.id
  state.check = { running: false, at: null, findings: [] }
  state.generation = null
  loadCheckpoint()
  loadCheck()
  await loadTree()
  await openPage(null)
}

async function opened (r) {
  await loadRequests(r.id)
  toast(`${r.created ? 'Started' : 'Opened'} ${r.id} on ${r.branch}`)
}

$('request').onchange = async () => {
  const v = $('request').value
  if (v !== NEW && v !== OPEN) return loadRequests(v)
  $('request').value = state.id ?? ''
  if (v === NEW) {
    return form('New request', 'Start', [
      { name: 'id', label: 'Id: its parent issue', placeholder: 'COV-700', pattern: '[A-Za-z0-9_\\-]+' },
      { name: 'title', label: 'Title', placeholder: 'What it changes' },
      { name: 'changelog', label: 'Changelog line', placeholder: 'One line for the changelog' },
    ], async (v) => opened(await api('POST', '/api/requests', v)))
  }
  const { requests } = await api('GET', '/api/requests/available').catch((err) => { toast(err.message); return { requests: null } })
  if (!requests) return
  const closed = requests.filter((r) => !r.open)
  if (!closed.length) return toast('Every request on main and on a branch is open')
  form('Open a request', 'Open', [
    { name: 'id', label: 'Request', options: closed.map((r) => ({ value: r.id, label: `${r.id}${r.branch ? ' (on its branch)' : ' (on main)'}` })) },
  ], async (v) => opened(await api('POST', `/api/requests/${encodeURIComponent(v.id)}/open`, {})))
}

$('close').onclick = async () => {
  const id = state.id
  if (!id || !confirm(`Close ${id}? Its worktree goes; its branch stays.`)) return
  try {
    await api('POST', `/api/requests/${encodeURIComponent(id)}/close`, {})
  } catch (err) {
    if (err.status !== 409 || !confirm(`${err.message}. Close anyway and lose them?`)) return toast(err.message)
    await api('POST', `/api/requests/${encodeURIComponent(id)}/close`, { force: true })
  }
  await loadRequests(null)
  toast(`Closed ${id}`)
}

api('GET', '/api/me')
  .then((me) => {
    state.me = me.name
    $('me').textContent = me.name
    $('me').style.background = colorOf(me.name)
  })
  .then(() => loadRequests())
  .catch((err) => toast(err.message))
