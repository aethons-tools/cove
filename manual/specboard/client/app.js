// The screen (manual-specboard.md, "The screen"): the request picker and
// bar, the books' page tree with the request applied, the open page
// rendered with the request applied and its changes marked, where the
// request is edited, the floating panel of a change, and the side: Check's
// findings, the Request tab and the prototypes beside the open page.
// Checkpoints and Check build on it (see the server's modules).
import { basicSetup } from 'codemirror'
import { Compartment, EditorState } from '@codemirror/state'
import { EditorView } from '@codemirror/view'
import * as decoding from 'lib0/decoding'
import { yCollab } from 'y-codemirror.next'
import { WebsocketProvider } from 'y-websocket'
import * as Y from 'yjs'
import { markdown } from './markdown.js'
import { around, lineOf, pairMarks, parsePlace, slotOf, sourceOffset, textOffset } from './places.js'

const $ = (id) => document.getElementById(id)
function el (tag, props = {}, ...kids) {
  const node = Object.assign(document.createElement(tag), props)
  node.append(...kids)
  return node
}
const NEW = '\u0000new'
const OPEN = '\u0000open'

// page is the open page's last render; marks its changes on the screen;
// slots the request's slots (GET /changes); live the open page's document,
// for awareness; panel the open panel.
const state = { id: null, me: 'unknown', origins: [], books: [], changes: null, generation: null, rendered: null, file: null, tab: 'request', hash: null, first: false, shown: null, page: null, marks: [], slots: new Map(), changeList: null, live: null, panel: null, check: { running: false, at: null, findings: [] } }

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
// (manual-specboard.md, "In the status page"): a page, a change, or a
// selection ({page, lines, slot, text}). It posts only to the Jam UI's
// origins (/api/me's origins, which alone may frame the board), never to
// '*': the browser delivers it only where the parent is one of them.
function point (at) {
  if (window.parent === window || !state.id || !state.origins.length) return
  const p = typeof at === 'string' ? { page: at } : at
  if (p.text) p.text = p.text.length > 80 ? p.text.slice(0, 80) : p.text
  const msg = { type: 'jam-point', point: { request: state.id, ...p } }
  for (const origin of state.origins) window.parent.postMessage(msg, origin)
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
        ? el('a', { className: 'gone', title: `${name}: removed by this request` }, text, el('button', { type: 'button', className: 'restore', textContent: 'Restore', title: `Take ${name} off the pages the request removes`, onclick: () => restore(it.file) }))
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
  if (out && state.file && state.rendered !== null && out.generation !== state.rendered) render()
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
// sheet, in the frame, with its changes marked and edited where they show
// (manual-specboard-marks.md, "Editing on the page").

const frame = $('frame')
const frameReady = new Promise((resolve) => {
  if (frame.contentDocument?.getElementById('doc')) resolve()
  else frame.addEventListener('load', resolve, { once: true })
})
const fdoc = () => frame.contentDocument
// fel is el in the frame's document.
function fel (tag, props = {}, ...kids) {
  const node = Object.assign(fdoc().createElement(tag), props)
  node.append(...kids)
  return node
}

// The server's own sync messages and close codes (src/cosync.js).
const MESSAGE_EPOCH = 100
const MESSAGE_SAVED = 101
const MESSAGE_CHANGED = 102
const CLOSE_REMOVED = 4404
const CLOSE_CLOSED = 4410

// live opens the document at room (/sync/<room>: a page or a slot of the
// open request) with this viewer's name and color. onReset follows a server
// that has a new copy of it (it restarted, or let the document go): the
// connection closes at once, before the old copy syncs back in, and the
// caller opens it again. onClose follows its page or slot going, or its
// request closing; onChanged, the request's files changing on disk.
function live (room, { onReset, onClose, onChanged } = {}) {
  const doc = new Y.Doc()
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
  const provider = new WebsocketProvider(`${proto}//${location.host}/sync`, room, doc, { disableBc: true })
  const s = { doc, provider, epoch: null, closed: false }
  s.close = () => {
    if (s.closed) return
    s.closed = true
    provider.destroy()
    doc.destroy()
  }
  provider.messageHandlers[MESSAGE_EPOCH] = (_, decoder) => {
    const epoch = decoding.readVarString(decoder)
    if (s.epoch && s.epoch !== epoch && !s.closed) {
      s.close()
      onReset?.()
    }
    s.epoch = epoch
  }
  provider.messageHandlers[MESSAGE_SAVED] = (_, decoder) => {
    decoding.readVarString(decoder)
    loadCheckpoint()
  }
  provider.messageHandlers[MESSAGE_CHANGED] = (_, decoder) => onChanged?.(decoding.readVarUint(decoder))
  provider.on('connection-close', (e) => {
    if (s.closed || (e?.code !== CLOSE_REMOVED && e?.code !== CLOSE_CLOSED)) return
    s.close()
    onClose?.(e.code)
  })
  provider.awareness.setLocalStateField('user', { name: state.me, color: colorOf(state.me), colorLight: colorOf(state.me) + '33' })
  return s
}

const roomOf = (path) => [state.id, ...path.split('/')].map(encodeURIComponent).join('/')

// watchPage opens the open page's document: on a page in the books it
// carries only awareness, everyone's selection on the rendered page, and
// tells the screen when the request's files change.
function watchPage (source) {
  if (state.live?.source === source && !state.live.closed) return
  state.live?.close()
  if (!source) {
    state.live = null
    paintPeople()
    return
  }
  const { id, file } = state
  const s = live(roomOf(source), {
    onReset: () => { if (state.live === s) { state.live = null; watchPage(source) } },
    onClose: (code) => {
      if (state.live !== s) return
      state.live = null
      if (code === CLOSE_CLOSED) {
        toast(`${id} was closed`)
        loadRequests(null).catch((err) => toast(err.message))
      } else {
        toast(`${file} was removed`)
        loadTree().then(() => openPage(null)).catch((err) => toast(err.message))
      }
    },
    onChanged: (generation) => {
      if (state.live !== s) return
      if (generation !== state.rendered) render()
      loadTree()
      loadChanges()
    },
  })
  s.source = source
  s.provider.awareness.on('change', () => {
    if (state.live !== s) return
    paintPeople()
    paintPeers()
  })
  state.live = s
}

// paintPeople shows who else has the page open.
function paintPeople () {
  const others = []
  const live = state.live
  if (live && !live.closed) {
    for (const [id, st] of live.provider.awareness.getStates()) {
      if (id !== live.doc.clientID && st.user) others.push(st.user)
    }
  }
  $('people').replaceChildren(...others.map((u) => {
    const chip = el('span', { className: 'chip', textContent: u.name })
    chip.style.background = u.color
    return chip
  }))
}

// openPage shows file (its path under metafore/books/); hash names a place
// on the page to scroll to (a link's fragment); first opens it at the
// request's first change on it.
async function openPage (file, { hash = null, first = false } = {}) {
  closePanel()
  state.file = file
  state.hash = hash
  state.first = first
  state.shown = null
  state.page = null
  $('path').textContent = file || 'No page open'
  paintTree()
  paintSide()
  paintTools()
  if (!file) {
    watchPage(null)
    return paintPage(null)
  }
  await render()
}

// render renders the open page; a page with a Mermaid fence renders again
// with its diagrams once the draft shows, or once typing pauses for 2 s.
async function render ({ diagrams = false } = {}) {
  const { id, file } = state
  if (!id || !file) return
  try {
    const out = await api('POST', reqPath('/render'), { file, diagrams })
    if (state.id !== id || state.file !== file) return
    state.rendered = out.generation
    state.page = out
    watchPage(out.source)
    await paintPage(out)
    paintTools()
    clearTimeout(state.diagramTimer)
    if (out.mermaid && !diagrams) state.diagramTimer = setTimeout(() => render({ diagrams: true }), 2000)
  } catch (err) {
    if (state.id === id && state.file === file) $('issues').textContent = `The page did not render: ${err.message}`
  }
}

// paintPage puts a render into the frame: its base is the page's URL, so its
// links and images resolve. Why the request renders as-is shows before the
// title.
async function paintPage (out) {
  await frameReady
  const doc = fdoc()
  const article = doc.getElementById('doc')
  if (!out) {
    article.replaceChildren()
    doc.getElementById('gutter').replaceChildren()
    doc.getElementById('peers').replaceChildren()
    $('issues').textContent = ''
    return
  }
  const scroll = state.shown === state.file ? frame.contentWindow.scrollY : 0
  state.shown = state.file
  doc.getElementById('base').href = `/site/${encodeURIComponent(state.id)}${out.url}`
  article.innerHTML = out.html
  for (const code of article.querySelectorAll('pre > code.language-diagram')) code.parentElement.classList.add('specboard-diagram')
  if (out.left) article.prepend(Object.assign(doc.createElement('p'), { className: 'specboard-left', textContent: out.left }))
  article.classList.toggle('specboard-new', out.added === state.id)
  markChanges(out)
  paintGutter()
  paintPeers()
  const issues = []
  if (out.unresolved) issues.push(`${out.unresolved} link${out.unresolved > 1 ? 's name' : ' names'} no page or section (in red).`)
  if (out.diagrams !== 'draft' && out.diagrams !== 'rendered') issues.push(`The diagrams did not render: ${out.diagrams}`)
  $('issues').textContent = issues.join(' ')
  const target = state.hash && doc.getElementById(state.hash)
  const change = state.first && article.querySelector('.sb-mine')
  state.first = false
  if (target) target.scrollIntoView()
  else if (change) change.scrollIntoView({ block: 'center' })
  else frame.contentWindow.scrollTo(0, scroll)
}

// markChanges colors the request's text by kind: a change's new text
// orange, with the text it replaces as its tooltip (its <del> hidden), an
// insert's green, and a delete's struck through in red. Each change keeps its
// request and slot. Another open request's anchors, of a request not applied,
// render as the as-is text: those show grey.
function markChanges (out) {
  const article = fdoc().getElementById('doc')
  for (const n of article.querySelectorAll('.change-nav')) n.remove()
  const els = [...article.querySelectorAll('ins[data-place], del[data-place]')]
  const marks = els.map((e) => ({ tag: e.tagName.toLowerCase(), place: e.dataset.place, req: e.closest('[data-req]')?.dataset.req }))
  state.marks = []
  for (const g of pairMarks(marks)) {
    const { req, slot } = slotOf(g.place)
    const ins = g.ins.map((i) => els[i])
    const del = g.del.map((i) => els[i])
    const mark = { req, slot, kind: g.kind, mine: req === state.id, els: g.kind === 'delete' ? del : ins, was: '' }
    if (g.kind === 'change') {
      mark.was = del.map((d) => d.textContent.trim()).join(' ')
      for (const d of del) d.classList.add('sb-hidden')
    }
    for (const e of mark.els) {
      e.classList.add(`sb-${g.kind}`, mark.mine ? 'sb-mine' : 'sb-after')
      // A block's marks are in a <div> with its slot's place.
      const box = e.parentElement?.matches('div.overlay-new, div.overlay-old') ? e.parentElement : null
      box?.classList.add(`sb-${g.kind}`)
      if (g.kind === 'change') e.title = `Was: ${mark.was || '(nothing)'}`
      e.dataset.sbReq = req
      e.dataset.sbSlot = slot
    }
    state.marks.push(mark)
  }
  // Another request's anchors, in the page's own text.
  const spans = [...article.querySelectorAll('span[data-place^="p:"]')].map((s) => ({ s, p: parsePlace(s.dataset.place) }))
  for (const a of out.anchors ?? []) {
    const hit = spans.filter(({ p }) => p.from < a.end && p.to > a.start).map(({ s }) => s)
    if (!hit.length) continue
    for (const s of hit) {
      s.classList.add('sb-other')
      s.dataset.sbReq = a.req
      s.dataset.sbSlot = a.slot
    }
    state.marks.push({ req: a.req, slot: a.slot, kind: a.kind, mine: false, els: hit, was: '', other: true })
  }
}

// topBlock is the block of the article that holds node.
function topBlock (node) {
  const article = fdoc().getElementById('doc')
  let n = node.nodeType === 1 ? node : node.parentElement
  while (n && n.parentElement !== article) n = n.parentElement
  return n
}

// paintGutter puts each change's request id beside its block: this
// request's in its color, another's in grey, and Stale on a stale slot.
function paintGutter () {
  const gutter = fdoc().getElementById('gutter')
  const rows = new Map()
  for (const m of state.marks ?? []) {
    const block = topBlock(m.els[0])
    if (!block) continue
    if (!rows.has(block)) rows.set(block, [])
    if (!rows.get(block).some((x) => x.req === m.req && x.slot === m.slot)) rows.get(block).push(m)
  }
  const top = fdoc().getElementById('doc').getBoundingClientRect().top - fdoc().body.getBoundingClientRect().top
  gutter.replaceChildren(...[...rows].map(([block, marks]) => {
    const row = fel('div', { className: 'sb-row' }, ...marks.map((m) => {
      const stale = m.mine && state.slots.get(m.slot)?.stale
      const chip = fel('span', { className: `sb-chip ${m.mine ? 'mine' : 'other'}`, title: `${m.req} slot ${m.slot}: ${m.kind}`, textContent: m.req, onclick: (e) => { e.stopPropagation(); openMark(m, chip) } })
      if (stale) chip.append(fel('b', { className: 'stale', textContent: ' Stale' }))
      return chip
    }))
    row.style.top = `${top + block.offsetTop}px`
    return row
  }))
}
window.addEventListener('resize', () => { if (state.page) paintGutter() })

// pointOf is the place of a DOM point on the page (a node and an offset, as
// a selection has them): {src, off}, an offset in the page's own source or a
// slot's text; or null.
function pointOf (node, offset) {
  if (node.nodeType !== 3) {
    const kids = node.childNodes
    const after = offset < kids.length ? textIn(kids[offset], 'first') : null
    if (after) return pointOf(after, 0)
    const before = offset > 0 ? textIn(kids[offset - 1], 'last') : null
    return before ? pointOf(before, before.data.length) : null
  }
  const span = node.parentElement?.closest('[data-place]')
  const p = parsePlace(span?.dataset.place)
  if (!p) return null
  // Offset k in the span's text.
  const r = fdoc().createRange()
  r.selectNodeContents(span)
  r.setEnd(node, offset)
  const k = r.toString().length
  return { src: p.src, off: sourceOffset(span.textContent, k, state.page.sources[p.src], p.from, p.to) }
}
function textIn (node, end) {
  if (node.nodeType === 3) return node
  const walker = fdoc().createTreeWalker(node, NodeFilter.SHOW_TEXT)
  let found = null
  while (walker.nextNode()) {
    found = walker.currentNode
    if (end === 'first') break
  }
  return found
}

// rangeOf is the DOM range of a place {src, start, end} on the page, for
// showing someone's selection; or null.
function rangeOf ({ src, start, end }) {
  const spans = [...fdoc().getElementById('doc').querySelectorAll('span[data-place]')]
    .map((s) => ({ s, p: parsePlace(s.dataset.place) }))
    .filter(({ s, p }) => p?.src === src && p.from <= end && p.to >= start && s.firstChild?.nodeType === 3)
  if (!spans.length) return null
  const source = state.page.sources[src]
  const a = spans[0]
  const b = spans.at(-1)
  const r = fdoc().createRange()
  r.setStart(a.s.firstChild, textOffset(a.s.textContent, start, source, a.p.from, a.p.to))
  r.setEnd(b.s.firstChild, textOffset(b.s.textContent, end, source, b.p.from, b.p.to))
  return r
}

// paintPeers shows everyone else's selection under their name.
function paintPeers () {
  const layer = fdoc()?.getElementById('peers')
  if (!layer) return
  const out = []
  const live = state.live
  if (live && !live.closed && state.page) {
    const base = fdoc().body.getBoundingClientRect()
    for (const [id, st] of live.provider.awareness.getStates()) {
      if (id === live.doc.clientID || !st.user || !st.sel) continue
      const r = rangeOf(st.sel)
      if (!r) continue
      const rects = [...r.getClientRects()]
      rects.forEach((rect, i) => {
        const box = fel('div', { className: 'sb-peer' })
        Object.assign(box.style, { left: `${rect.left - base.left}px`, top: `${rect.top - base.top}px`, width: `${Math.max(rect.width, 2)}px`, height: `${rect.height}px`, borderColor: st.user.color })
        if (i === 0) {
          const name = fel('span', { className: 'sb-name', textContent: st.user.name })
          name.style.background = st.user.color
          box.append(name)
        }
        out.push(box)
      })
    }
  }
  layer.replaceChildren(...out)
}

// selection is the selection on the page: {range, a, b}, a and b being the
// places of its start and end; or null.
function selection () {
  const sel = frame.contentWindow.getSelection()
  if (!sel?.rangeCount || !state.page) return null
  const range = sel.getRangeAt(0)
  if (!fdoc().getElementById('doc').contains(range.commonAncestorContainer)) return null
  const a = pointOf(range.startContainer, range.startOffset)
  const b = range.collapsed ? a : pointOf(range.endContainer, range.endOffset)
  return a && b ? { range, a, b } : null
}

// lines is the first and last line of the page's source a place covers: a
// place in a slot's text is its anchor's.
function lines (src, start, end) {
  const own = state.page?.sources.p ?? ''
  if (src === 'p') return [lineOf(own, start), lineOf(own, end)]
  const s = slotOf(src)
  const info = s?.req === state.id && state.slots.get(s.slot)
  if (info?.line) return [info.line, info.line]
  const a = state.page?.anchors.find((x) => x.req === s?.req && x.slot === s?.slot)
  return a ? [lineOf(own, a.start), lineOf(own, a.end)] : undefined
}

// pointAt tells the status page what the selection or caret points at.
function pointAtSelection () {
  const s = selection()
  if (!s) return
  const text = s.range.toString().trim()
  if (state.live && !state.live.closed) state.live.provider.awareness.setLocalStateField('sel', s.a.src === s.b.src ? { src: s.a.src, start: s.a.off, end: s.b.off } : null)
  if (!text) return
  const slot = slotOf(s.a.src)
  point({ page: state.file, lines: lines(s.a.src, s.a.off, s.b.off), ...(slot && { slot: slot.slot }), text })
}

frameReady.then(() => {
  const doc = fdoc()
  const article = doc.getElementById('doc')
  // A caret on click, as in a text editor; typing doesn't change the page.
  article.contentEditable = 'true'
  article.spellcheck = false
  for (const ev of ['beforeinput', 'paste', 'drop', 'cut', 'dragstart']) article.addEventListener(ev, (e) => e.preventDefault())
  doc.addEventListener('selectionchange', () => {
    clearTimeout(state.pointTimer)
    state.pointTimer = setTimeout(pointAtSelection, 150)
  })
  doc.addEventListener('keydown', onPageKey)
  doc.addEventListener('click', onPageClick)
  frame.contentWindow.addEventListener('scroll', () => { if (state.panel) placePanel(state.panel.at) })
})

// onPageClick follows a link, or opens a change's panel; on a page the
// request adds, a click opens the block's Markdown in the panel.
async function onPageClick (e) {
  const a = e.target.closest?.('a[href]')
  if (a) return followLink(e, a)
  const mark = e.target.closest?.('[data-sb-slot]')
  if (mark) {
    const m = state.marks.find((x) => x.req === mark.dataset.sbReq && x.slot === mark.dataset.sbSlot)
    if (m) return openMark(m, mark)
  }
  if (state.page?.added === state.id) {
    const block = topBlock(e.target)
    const p = parsePlace(block?.dataset?.place)
    if (p?.src === 'p') openSource({ from: p.from, to: p.to, at: block })
  }
}

// A link on the page to a place on it scrolls there; one to another page
// opens that page; one to another site opens in a new tab.
async function followLink (e, a) {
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
      const target = hash && fdoc().getElementById(hash)
      if (target) target.scrollIntoView()
      return
    }
    await openPage(file, { hash })
  } catch (err) {
    toast(err.message)
  }
}

// onPageKey places a change where the caret or selection is: `+` inserts,
// Enter changes the selection, and Delete or Backspace deletes it. In this
// request's own change, each opens that change's panel instead.
function onPageKey (e) {
  if (e.key === 'Escape') return closePanel()
  if (!['+', 'Enter', 'Delete', 'Backspace'].includes(e.key)) return
  e.preventDefault()
  const s = selection()
  if (!s) return toast('Click in the page first, to put the caret there')
  const own = s.range.startContainer.parentElement?.closest?.('[data-sb-slot]')
  if (own?.dataset.sbReq === state.id) {
    const m = state.marks.find((x) => x.mine && x.slot === own.dataset.sbSlot)
    if (m) return openMark(m, own)
  }
  if (s.a.src !== s.b.src) return toast('A selection takes one text: the page\'s, or one change\'s')
  const where = { file: state.file, src: s.a.src, start: s.a.off, end: s.b.off }
  const at = s.range
  if (e.key === '+') {
    // At the start or end of a block, blocks of their own go there.
    const block = topBlock(s.range.startContainer)
    const p = parsePlace(block?.dataset?.place)
    if (p && p.src === where.src) {
      const r = fdoc().createRange()
      r.selectNodeContents(block)
      r.setEnd(s.range.startContainer, s.range.startOffset)
      const before = r.toString().trim()
      r.selectNodeContents(block)
      r.setStart(s.range.startContainer, s.range.startOffset)
      const after = r.toString().trim()
      if (!before) Object.assign(where, { start: p.from, end: p.from, block: true })
      else if (!after) Object.assign(where, { start: p.to, end: p.to, block: true })
    }
    return openDialog({ kind: 'insert', where, at })
  }
  if (s.range.collapsed) return toast(`Select the text to ${e.key === 'Enter' ? 'change' : 'delete'} first`)
  if (e.key === 'Enter') return openDialog({ kind: 'change', where, at, original: state.page.sources[where.src]?.slice(where.start, where.end) ?? s.range.toString() })
  placeChange({ kind: 'delete', ...where }).catch((err) => toast(err.message))
}

// placeChange asks the server to place a change; the page renders again.
// Its span's text as this render has it goes along (expect), unless the
// body has it already, so the server refuses it if the text changed since.
async function placeChange (body) {
  const expect = body.expect ?? around(state.page?.sources?.[body.src] ?? '', body.start, body.end ?? body.start)
  const out = await api('POST', reqPath('/place'), { ...body, expect })
  await render()
  loadTree()
  loadChanges()
  return out
}

// --- the panel, floating beside the change it opens from: the original
// text, read-only, and the slot's text, in a Markdown editor that everyone
// types in at once; another request's change, read-only; or a dialog that
// asks a new change's text.

const editor = new EditorView({ parent: $('peditor') })

// placePanel puts the panel under `at`, an element or a range in the frame,
// or at the top of the page with none.
function placePanel (at) {
  const panel = $('panel')
  const box = panel.parentElement.getBoundingClientRect()
  const doc = at?.startContainer?.ownerDocument ?? at?.ownerDocument
  const pane = doc === fdoc() ? $('pane').getBoundingClientRect() : box
  const r = at?.getBoundingClientRect() ?? { left: 16, bottom: 34 }
  const width = panel.offsetWidth || 460
  panel.style.left = `${Math.max(8, Math.min(pane.left - box.left + r.left, box.width - width - 8))}px`
  panel.style.top = `${Math.max(8, Math.min(pane.top - box.top + r.bottom + 6, box.height - 120))}px`
}

// showPanel opens the panel in a mode: own (a change of this request:
// editor, Drop, Re-anchor when stale), other (another request's change,
// read-only), dialog (a new change's text: Save) or source (a page the
// request adds, whole).
function showPanel ({ mode, title, original = null, at = null }) {
  closePanel()
  state.panel = { mode, at }
  const panel = $('panel')
  panel.className = `panel on ${mode}`
  $('ptitle').textContent = title
  $('porig').textContent = original ?? ''
  $('porigl').hidden = $('porig').hidden = original === null
  $('perr').textContent = ''
  $('peditor').hidden = !(mode === 'own' || mode === 'source')
  $('ptext').hidden = !(mode === 'other' || mode === 'dialog')
  $('ptext').readOnly = mode === 'other'
  $('prow').hidden = mode !== 'dialog'
  $('pdrop').hidden = mode !== 'own'
  $('preanchor').hidden = true
  $('plabel').textContent = { own: 'Current text (Markdown): typing edits the slot', source: 'The page (Markdown): typing edits it', other: 'Its text: select and press Enter, + or Delete to write this request after it', dialog: 'New text (Markdown)' }[mode]
  placePanel(at)
  return state.panel
}

function closePanel () {
  const p = state.panel
  if (!p) return
  state.panel = null
  p.sync?.close()
  $('panel').className = 'panel'
  editor.setState(EditorState.create({ doc: '' }))
}
$('pclose').onclick = closePanel
$('pcancel').onclick = closePanel

// openMark opens a change's panel: this request's to edit, another's
// read-only.
function openMark (m, at) {
  const info = m.mine ? state.slots.get(m.slot) : null
  point({ page: state.file, ...(info?.line && { lines: [info.line, info.line] }), slot: m.slot, text: m.els.map((e) => e.textContent).join(' ') })
  return m.mine ? openOwn(m.slot, at) : openOther(m.req, m.slot, at)
}

// bindEditor puts the document at room in the panel's editor, once synced;
// offline it is read-only, so no typing is lost when it loads again.
function bindEditor (p, room, { select = null, onReset }) {
  const writable = new Compartment()
  const online = (on) => EditorState.readOnly.of(!on)
  const s = live(room, {
    onReset,
    onClose: () => {
      if (state.panel !== p) return
      toast('That change was dropped')
      closePanel()
    },
  })
  p.sync = s
  editor.setState(EditorState.create({ doc: '', extensions: [EditorState.readOnly.of(true)] }))
  const text = s.doc.getText('text')
  s.provider.on('status', ({ status }) => {
    if (state.panel === p && p.bound) editor.dispatch({ effects: writable.reconfigure(online(status === 'connected')) })
  })
  s.provider.on('sync', function synced (ok) {
    if (!ok || state.panel !== p) return
    s.provider.off('sync', synced)
    const len = text.length
    editor.setState(EditorState.create({
      doc: text.toString(),
      selection: select ? { anchor: Math.min(select.from, len), head: Math.min(select.to, len) } : undefined,
      extensions: [basicSetup, markdown(), EditorView.lineWrapping, yCollab(text, s.provider.awareness), writable.of(online(s.provider.wsconnected)),
        EditorView.domEventHandlers({ keydown: (e) => { if (e.key === 'Escape') closePanel() } })],
    }))
    p.bound = true
    if (select) editor.dispatch({ effects: EditorView.scrollIntoView(Math.min(select.from, len), { y: 'start' }) })
  })
}

// openOwn opens a change of this request: its original text, and its slot's
// text in the editor, co-edited (a delete has none); Drop, and Re-anchor on
// a stale slot.
async function openOwn (slot, at) {
  const p = showPanel({ mode: 'own', title: `${state.id} · slot ${slot}`, original: '', at })
  p.slot = slot
  try {
    const info = await api('GET', reqPath(`/slots/${encodeURIComponent(state.id)}/${encodeURIComponent(slot)}`))
    if (state.panel !== p) return
    $('ptitle').textContent = `${state.id} · slot ${slot} · ${info.kind ?? 'no anchor'}${info.stale ? ' · Stale' : ''}`
    $('porig').textContent = info.kind === 'insert' ? '(nothing: an insert)' : info.original || '(nothing)'
    $('preanchor').hidden = !info.stale
    if (info.kind === 'delete') {
      $('plabel').textContent = 'Deleted: Drop brings it back'
      $('peditor').hidden = true
      return
    }
  } catch (err) {
    if (state.panel === p) $('perr').textContent = err.message
    return
  }
  bindEditor(p, roomOf(`slot/${slot}`), { onReset: () => { if (state.panel === p) openOwn(slot, at) } })
}

$('pdrop').onclick = async () => {
  const p = state.panel
  if (p?.mode !== 'own') return
  try {
    await api('POST', reqPath('/drop'), { slot: p.slot })
    closePanel()
    await render()
    loadTree()
    loadChanges()
  } catch (err) {
    $('perr').textContent = err.message
  }
}

$('preanchor').onclick = async () => {
  const p = state.panel
  if (p?.mode !== 'own') return
  try {
    await api('POST', reqPath('/reanchor'), { slot: p.slot })
    $('preanchor').hidden = true
    $('ptitle').textContent = $('ptitle').textContent.replace(' · Stale', '')
    await loadChanges()
  } catch (err) {
    $('perr').textContent = err.message
  }
}

// openOther opens another request's change, read-only: selecting in its text
// and pressing Enter, + or Delete places this request's anchor there, after
// that request.
async function openOther (req, slot, at) {
  const p = showPanel({ mode: 'other', title: `${req} · slot ${slot} · read-only`, original: '', at })
  Object.assign(p, { req, slot })
  $('ptext').value = ''
  try {
    const info = await api('GET', reqPath(`/slots/${encodeURIComponent(req)}/${encodeURIComponent(slot)}`))
    if (state.panel !== p) return
    $('ptitle').textContent = `${req} · slot ${slot} · ${info.kind ?? ''} · read-only: Enter, + or Delete in its text writes ${state.id} after ${req}`
    $('porig').textContent = info.kind === 'insert' ? '(nothing: an insert)' : info.original || '(nothing)'
    $('ptext').value = info.text
  } catch (err) {
    if (state.panel === p) $('perr').textContent = err.message
  }
}

// openDialog asks a new change's text: Save places it, Escape places
// nothing. A change placed in another request's text opens in its panel.
function openDialog ({ kind, where, at, original = null, from = null }) {
  const title = `${kind === 'insert' ? 'Insert' : 'Change'} · ${state.id} · new slot`
  const p = showPanel({ mode: 'dialog', title, original: kind === 'insert' ? '(nothing: an insert)' : original, at })
  // What the span holds now, before another render.
  where = { ...where, expect: where.expect ?? around(state.page?.sources?.[where.src] ?? '', where.start, where.end ?? where.start) }
  Object.assign(p, { kind, where, from })
  $('ptext').value = kind === 'change' ? original ?? '' : ''
  $('ptext').focus()
}

$('psave').onclick = async () => {
  const p = state.panel
  if (p?.mode !== 'dialog') return
  try {
    const out = await placeChange({ kind: p.kind, ...p.where, text: $('ptext').value })
    closePanel()
    if (p.from && out.slot) openOwn(out.slot, p.from)
  } catch (err) {
    if (state.panel === p) $('perr').textContent = err.message
  }
}

// In the panel's text: Escape closes it; in another request's text, `+`
// (with no selection needed), Enter and Delete place this request's change
// there.
$('ptext').addEventListener('keydown', (e) => {
  const p = state.panel
  if (e.key === 'Escape') return closePanel()
  if (p?.mode !== 'other') return
  if (!['+', 'Enter', 'Delete', 'Backspace'].includes(e.key)) return
  e.preventDefault()
  const t = $('ptext')
  const where = { file: state.file, src: `s:${p.req}/${p.slot}`, start: t.selectionStart, end: t.selectionEnd }
  where.expect = around(t.value, where.start, where.end)
  const at = p.at
  if (e.key === '+') return openDialog({ kind: 'insert', where: { ...where, end: where.start, expect: around(t.value, where.start, where.start) }, at, from: at })
  if (where.start === where.end) return toast(`Select the text to ${e.key === 'Enter' ? 'change' : 'delete'} first`)
  if (e.key === 'Enter') return openDialog({ kind: 'change', where, at, original: t.value.slice(where.start, where.end), from: at })
  placeChange({ kind: 'delete', ...where })
    .then((out) => { if (out.slot) openOwn(out.slot, at) })
    .catch((err) => { if (state.panel === p) $('perr').textContent = err.message })
})

// openSource opens a page the request adds in the panel, whole, front
// matter included, with the block from-to selected.
function openSource ({ from = 0, to = 0, at = null } = {}) {
  const source = state.page?.source
  if (!source || state.page.added !== state.id) return
  const p = showPanel({ mode: 'source', title: `Source · ${state.file}`, at })
  bindEditor(p, roomOf(source), { select: { from, to }, onReset: () => { if (state.panel === p) openSource({ from, to, at }) } })
}
$('source').onclick = () => openSource()

// --- the request's pages: New page, Remove and Restore
// (manual-specboard-marks.md, "Pages").

// paintTools enables Remove on an open page, and Source on a page the
// request adds.
function paintTools () {
  $('newpage').disabled = !state.id
  $('remove').disabled = !state.file
  $('source').hidden = !(state.page && state.page.added === state.id)
}

$('newpage').onclick = () => {
  const areas = state.books.filter((b) => !b.error).flatMap((b) => (b.areas ?? []).map((a) => ({ value: JSON.stringify([b.book, a]), label: `${b.title}${a ? `: ${a}` : ''}` })))
  if (!areas.length) return toast('No book to add a page to')
  form('New page', 'Create', [
    { name: 'where', label: 'Book and area', options: areas },
    { name: 'path', label: 'Path in the area', placeholder: 'dir/name.md', pattern: '[A-Za-z0-9_][\\w.\\/\\-]*\\.md' },
    { name: 'title', label: 'Title', placeholder: 'What the page is about' },
  ], async (v) => {
    const [book, area] = JSON.parse(v.where)
    const { file } = await api('POST', reqPath('/pages'), { book, area, path: v.path, title: v.title })
    await loadTree()
    await openPage(file)
    toast(`Added ${file}`)
  })
}

$('remove').onclick = async () => {
  const file = state.file
  if (!file) return
  const added = state.page?.added === state.id
  if (!confirm(added ? `Remove ${file}? Its file and its nav entry go.` : `Remove ${file}? The request lists it under removes; its nav entry goes when the request is applied.`)) return
  try {
    await api('POST', reqPath('/remove'), { file })
    await loadTree()
    loadChanges()
    await openPage(null)
    toast(`Removed ${file}`)
  } catch (err) {
    toast(err.message)
  }
}

async function restore (file) {
  try {
    await api('POST', reqPath('/restore'), { file })
    await loadTree()
    loadChanges()
    toast(`Restored ${file}`)
  } catch (err) {
    toast(err.message)
  }
}

// loadChanges reads the request's changes: its pages and slots
// (GET /changes), for the gutter's Stale and the Request tab.
async function loadChanges () {
  const id = state.id
  const out = id ? await api('GET', reqPath('/changes')).catch(() => null) : null
  if (state.id !== id) return
  state.slots = new Map((out?.slots ?? []).map((s) => [s.slot, s]))
  state.changeList = out
  if (state.page) paintGutter()
  paintSide()
}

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

// paintChanges lists the pages the request changes, adds and removes, in
// nav order, each a link that opens its page at its first change.
function paintChanges () {
  const c = state.changeList
  if (!state.id) return []
  const pages = (c?.pages ?? []).filter((p) => !/(^|\/)nav\.md$/.test(p.page))
  if (!c || (!pages.length && !c.removed.length)) return [el('p', { className: 'empty', textContent: 'The request changes no page yet.' })]
  const list = (title, files, link = true) => files.length
    ? [el('h5', { textContent: title }), el('ul', {}, ...files.map((f) => el('li', {}, link ? el('a', { textContent: f, onclick: () => openPage(f, { first: true }) }) : f)))]
    : []
  return [
    ...list('Changes', pages.filter((p) => p.kind === 'changed').map((p) => p.page)),
    ...list('Adds', pages.filter((p) => p.kind === 'new').map((p) => p.page)),
    ...list('Removes', c.removed, false),
  ]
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
    // A finding in a slot's text has the page it renders on.
    const page = pageOf(f.page ?? f.file)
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
  paintTools()
  state.check = { running: false, at: null, findings: [] }
  state.generation = null
  state.rendered = null
  state.slots = new Map()
  state.changeList = null
  loadCheckpoint()
  loadCheck()
  loadChanges()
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
    state.origins = me.origins || []
    $('me').textContent = me.name
    $('me').style.background = colorOf(me.name)
  })
  .then(() => loadRequests())
  .catch((err) => toast(err.message))
