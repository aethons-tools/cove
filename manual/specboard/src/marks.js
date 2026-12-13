// Marks (manual-specboard-marks.md): the request's changes, placed on the
// page rendered with the request applied. Each change a person places there
// is an anchor, in a page in the books or in another request's slot text,
// and a slot in request.yml, written with the book build's request writer
// (requests/edit.js), so nobody types an anchor or a hash. A page the request
// adds is its text throughout, so an edit there changes the file. New page,
// Remove and Restore change the request's pages.
//
// A place is where a span of the rendered page comes from (the book build's
// places): `p`, the page's own source, or `s:<req>/<slot>`, a slot's text,
// with offsets there.
import { existsSync } from 'node:fs'
import { mkdir, readFile, rm, writeFile } from 'node:fs/promises'
import { dirname, join, posix } from 'node:path'
import { BOOKS } from './config.js'
import { holds } from '../client/places.js'
import { bookbuild } from './render.js'
import { dirOf } from './requests.js'
import * as books from './books.js'

const KINDS = ['change', 'insert', 'delete']
// A page path in a book, like dir/name.md.
const MD_PAGE = /^[A-Za-z0-9_][A-Za-z0-9_./-]*\.md$/
// A slot's place: s:<req>/<slot>.
const SLOT_SRC = /^s:([^/]+)\/(.+)$/

// navItems reads a nav.md's lines: each list item with its line, indent,
// marker, and the book path its link names (relative to the nav file's
// folder, area), if it links to a page.
const NAV_ITEM = /^( *)([-*+]) (.*)$/
const NAV_LINK = /\[([^\]]*)\]\(([^)\s]+)\)/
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
    out.push({ i, indent: m[1].length, marker: m[2], target })
  })
  return out
}
const indentOf = (line) => /^ */.exec(line)[0].length
const areaOf = (nav) => posix.dirname(nav) === '.' ? '' : posix.dirname(nav)

// linkTarget is the book path a nav slot's text, a link, names, from a nav
// file in area; or null.
function linkTarget (text, area) {
  const link = NAV_LINK.exec(text ?? '')
  return link ? navItems([`- ${link[0]}`], area)[0].target : null
}

// wholeBlock says whether id's inline anchor for slot in text holds the
// whole of a top-level paragraph or heading: alone on its lines, but for a
// heading's #s.
function wholeBlock (text, id, slot, model) {
  const a = model.findAnchors(text).anchors.find((x) => x.req === id && x.id === slot)
  if (!a) return false
  const before = text.slice(text.lastIndexOf('\n', a.start - 1) + 1, a.start)
  const after = text.slice(a.end, (text.indexOf('\n', a.end) + 1 || text.length + 1) - 1)
  return /^(#{1,6} +)?$/.test(before) && !after.trim()
}

// header is a new page's front matter and title, by book: the manual's id
// and conventions, the architecture book's metadata (markdown-books.md,
// "Front matter"), or empty front matter.
export function header (name, area, path, title, today) {
  let front = ''
  if (name === 'jam') front = `id: ${area || 'ROOT'}/${path.replace(/\.md$/, '')}\nconventions: []\n`
  if (name === 'architecture') front = `summary: \nread_when: \nowns: \nprereqs: \ntier: leaf\nupdated: ${today}\n`
  return `---\n${front}---\n# ${title}\n`
}

const fail = (status, message) => Object.assign(new Error(message), { status })

// bookPage checks file, a page's path under metafore/books/ from a request
// body: a book's .md page, not its nav, with nothing that leaves the books.
export function bookPage (file) {
  if (typeof file !== 'string' || !MD_PAGE.test(file) || file.split('/').some((p) => p === '..' || p === '.' || p === '') || posix.basename(file) === 'nav.md' || !file.includes('/')) {
    throw fail(400, `file ${JSON.stringify(file)}: a page of a book, like book/dir/name.md`)
  }
  return file
}

// checkSpan refuses a change whose span no longer holds what the client
// saw there when it rendered (expect, places.js's around): someone changed
// the text since, and the offsets would land on other text.
// A span that isn't in the text at all is a bad request, not a stale one.
function checkSpan (text, start, end, expect) {
  if (!(start >= 0 && start <= end && end <= text.length)) throw fail(422, `the span ${start}-${end} isn't in the text, 0-${text.length}`)
  if (!holds(text, start, end, expect)) {
    throw fail(409, 'the text there has changed since the page rendered: place it again on the page as it is now')
  }
}

export function mount (app) {
  const sync = app.cosync
  const wtFile = (wt, file) => join(wt, ...file.split('/'))

  // run turns the writer's Refusal into a 422 that says why, and an error
  // with a status into that status.
  const run = async (fn) => {
    try {
      return await fn()
    } catch (err) {
      if (err.name === 'Refusal') throw new app.HTTPError(422, err.reasons.join('; '))
      if (err.status) throw new app.HTTPError(err.status, err.message)
      throw err
    }
  }

  // changed reads the request's files again and tells its editors, so the
  // page renders with what was placed.
  const changed = (id) => app.preview.resync(id)

  // model is the request tooling's model of a request's worktree.
  const modelOf = async (wt) => (await bookbuild()).requests.model(wt)

  // anchorOf is the anchor of id's slot, with its place, in model m; or null.
  const anchorOf = (m, id, slot) => m.anchors.find((a) => a.req === id && a.id === String(slot)) ?? null

  // pageOfAnchor is the page an anchor shows on: its own, or the page of the
  // anchor of the slot whose text holds it.
  const pageOfAnchor = (m, a) => {
    for (let at = a, n = 0; at && n < 20; n++) {
      if (at.place.page) return { page: at.place.page, line: at.line }
      at = anchorOf(m, at.place.req, at.place.slot)
    }
    return { page: null, line: null }
  }

  // slotInfo is a slot of request req, as the screen shows it in the gutter
  // and the panel, from model m; strip is model.js's.
  const slotInfo = (m, strip, req, slot) => {
    const r = m.requests.get(req)
    const s = r?.slots.get(String(slot))
    if (!s) return null
    const a = anchorOf(m, req, slot)
    const { page, line } = a ? pageOfAnchor(m, a) : { page: null, line: null }
    let original = ''
    if (a?.inner) {
      const holder = a.place.page !== undefined ? m.pages.get(a.place.page) : m.requests.get(a.place.req)?.slots.get(a.place.slot)?.text
      original = holder === undefined ? '' : strip(holder, undefined, a.inner.start, a.inner.end)
    }
    const stale = !!m.states.get(req)?.stale.some((x) => x.slot === String(slot))
    return {
      req,
      slot: String(slot),
      kind: a?.kind ?? null,
      form: a?.form ?? null,
      page,
      line,
      ...(a?.place.req && { in: { req: a.place.req, slot: a.place.slot } }),
      stale,
      text: s.text ?? '',
      original,
      title: r.title,
    }
  }

  // GET the pages the request changes and adds, in nav order, the pages it
  // removes, and its slots: {pages: [{page, kind}], removed: [page], slots:
  // [{slot, page, line, kind, form, stale, in?}]}, `in` naming the request
  // and slot whose text holds the slot's anchor.
  app.route('GET', '/api/requests/:id/changes', async ({ params }) => {
    const { id } = params
    const wt = await app.worktree(id)
    const c = await app.preview.catalog(id)
    await c.settled()
    const order = new Map()
    for (const b of books.tree(c)) for (const it of b.items) if (it.file && !order.has(it.file)) order.set(it.file, order.size)
    const byNav = (x, y) => (order.get(x.page) ?? Infinity) - (order.get(y.page) ?? Infinity) || (x.page < y.page ? -1 : 1)
    const pages = [
      ...c.changes.changed.map((page) => ({ page, kind: 'changed' })),
      ...c.changes.added.map((page) => ({ page, kind: 'new' })),
    ].sort(byNav)
    const m = await modelOf(wt)
    const { strip } = (await bookbuild()).requests
    const r = m.requests.get(id)
    const slots = r
      ? [...r.slots.keys()].map((slot) => {
          const { req: _, text, original, title, ...rest } = slotInfo(m, strip, id, slot)
          return rest
        })
      : []
    return { pages, removed: c.changes.removed.map((x) => x.page), slots }
  })

  // GET a slot of a request (this one's or another's, in this request's
  // worktree): its kind and form, the page and line of its anchor, the text
  // its anchor encloses now (original), its text, and whether it is stale.
  app.route('GET', '/api/requests/:id/slots/:req/:slot', async ({ params }) => {
    const wt = await app.worktree(params.id)
    const m = await modelOf(wt)
    const info = slotInfo(m, (await bookbuild()).requests.strip, params.req, params.slot)
    if (!info) throw new app.HTTPError(404, `${params.req} has no slot ${params.slot}`)
    return info
  })

  // POST {kind, file, src, start, end, text, block} places a change of kind
  // (change, insert or delete) on the page at file (its path under
  // metafore/books/), on the span start-end of the text src names: `p`, the
  // page's own, or `s:<req>/<slot>`, another request's slot text. text is a
  // change's or an insert's. block says an insert goes in blocks of its own,
  // at start, the start or end of a top-level block. On a page the request
  // adds, it edits the file. It returns {slot}: the new slot's id, or null
  // on a page the request adds.
  app.route('POST', '/api/requests/:id/place', async ({ req, params, body }) => {
    const { id } = params
    const wt = await app.worktree(id)
    const by = app.viewer(req)
    const { kind, file, src, start, end = start, text = '', expect } = body
    if (!KINDS.includes(kind)) throw new app.HTTPError(400, `kind: one of ${KINDS.join(', ')}`)
    if (typeof file !== 'string' || typeof src !== 'string' || !Number.isInteger(start) || !Number.isInteger(end) || typeof text !== 'string') {
      throw new app.HTTPError(400, 'the body needs a file, a src, a start, an end and a text')
    }
    if (typeof expect?.before !== 'string' || typeof expect?.text !== 'string' || typeof expect?.after !== 'string') {
      throw new app.HTTPError(400, 'expect: {before, text, after}, the span\'s text and what is round it as the page rendered')
    }
    await run(async () => bookPage(file))
    const c = await app.preview.catalog(id)
    await c.settled()
    const out = await run(async () => {
      if (src === 'p' && c.added.has(file)) {
        if (c.added.get(file) !== id) throw fail(422, `${c.added.get(file)} adds ${file}: write after it in its own text`)
        return editNewPage(id, wt, c.source(file), { kind, start, end, text, block: !!body.block, expect }, by)
      }
      if (src === 'p') return placeInPage(id, wt, file, { kind, start, end, text, block: !!body.block, expect }, by)
      const s = SLOT_SRC.exec(src)
      if (!s) throw fail(400, `src: p, or s:<req>/<slot>, not ${src}`)
      if (s[1] === id) throw fail(422, `that's in ${id}'s own change, slot ${s[2]}: change it in its panel`)
      return placeAfter(id, wt, s[1], s[2], { kind, start, end, text, expect }, by)
    })
    await changed(id)
    return out
  })

  // place puts an anchor of kind for a new slot of id in text, on the span
  // start-end: a delete within a line of text is an inline change with
  // empty text, across blocks a delete container, and an insert with block
  // a leaf. It returns {text, slot}, slot being the new slot's fields.
  async function place (text, id, slot, { kind, start, end, text: slotText, block = false, expect }) {
    checkSpan(text, start, end, expect)
    const { edit } = await bookbuild()
    // An insert in blocks of its own goes in the blank line beside the block
    // it is at the start or end of, where only a leaf can go.
    if (kind === 'insert' && block) {
      if (start > 0 && text[start - 1] === '\n') start--
      else if (text[start] === '\n') start++
      end = start
    }
    if (kind === 'delete') {
      const inline = (() => {
        try {
          return edit.placeAnchor(text, { req: id, slot, kind: 'change', start, end })
        } catch {
          return null
        }
      })()
      if (inline?.form === 'inline' && !wholeBlock(inline.text, id, slot, (await bookbuild()).requests)) {
        return { text: inline.text, slot: { anchored: inline.anchored, text: '' } }
      }
      const placed = edit.placeAnchor(text, { req: id, slot, kind: 'delete', start, end })
      return { text: placed.text, slot: { anchored: placed.anchored } }
    }
    const placed = edit.placeAnchor(text, { req: id, slot, kind, start, end })
    return { text: placed.text, slot: kind === 'insert' ? { text: slotText } : { anchored: placed.anchored, text: slotText } }
  }

  // placeInPage places an anchor in a page in the books, and its slot.
  async function placeInPage (id, wt, file, change, by) {
    const page = `${BOOKS}/${file}`
    const abs = wtFile(wt, page)
    if (!existsSync(abs)) throw fail(404, `${file} is not a page in the books`)
    return sync.updateRequest(id, async (r, onFail) => {
      const { edit } = await bookbuild()
      const slot = edit.nextSlot(r)
      const was = await readFile(abs, 'utf8')
      const placed = await place(was, id, slot, change)
      r.slots.set(slot, placed.slot)
      // Refused here, the page is left as it was; should request.yml fail
      // to write after, the page goes back.
      edit.writeRequest(r)
      onFail(() => sync.write(abs, was))
      await sync.write(abs, placed.text)
      app.events.emit('page-saved', { id, files: [page], by })
      return { slot }
    }, by)
  }

  // placeAfter places id's anchor in request other's slot text, in its
  // request.yml, and adds other to id's after.
  async function placeAfter (id, wt, other, otherSlot, change, by) {
    const m = await modelOf(wt)
    const { requests: model } = await bookbuild()
    if (!m.requests.has(other)) throw fail(404, `no request ${other}`)
    return sync.updateRequest(id, async (r) => {
      const { edit } = await bookbuild()
      if (!r.after.includes(other) && model.goesRound(id, (b) => b === id ? [...r.after, other] : m.requests.get(b)?.after ?? [])) {
        throw fail(422, `${other} is after ${id} already: ${id} can't be after ${other}`)
      }
      const slot = edit.nextSlot(r)
      let fields
      await sync.updateRequest(id, async (o) => {
        const s = o.slots.get(String(otherSlot))
        if (s?.text === undefined) throw fail(404, `${other} has no slot ${otherSlot} with text`)
        const placed = await place(s.text, id, slot, change)
        s.text = placed.text
        fields = placed.slot
        r.slots.set(slot, fields)
        if (!r.after.includes(other)) r.after.push(other)
        // Refused here, other's request.yml is left as it was.
        edit.writeRequest(r)
      }, by, { req: other })
      return { slot }
    }, by)
  }

  // editNewPage changes a page the request adds where the change lands: an
  // insert puts text there (between blocks, with block), a change replaces
  // the span, and a delete removes it.
  async function editNewPage (id, wt, source, { kind, start, end, text, block, expect }, by) {
    const abs = wtFile(wt, source)
    if (!existsSync(abs)) throw fail(404, `${source} is not there`)
    await sync.edit(id, { file: source, abs }, (t) => {
      checkSpan(t.toString(), start, end, expect)
      if (kind !== 'insert') t.delete(start, end - start)
      if (kind === 'delete') return
      let put = text
      if (kind === 'insert' && block) {
        // Blocks of their own, with a blank line before and after.
        const all = t.toString()
        const before = all.slice(0, start)
        const rest = all.slice(start)
        const lead = start === 0 || before.endsWith('\n\n') ? '' : before.endsWith('\n') ? '\n' : '\n\n'
        put = lead + text.replace(/\n+$/, '') + (rest === '' ? '\n' : rest.startsWith('\n') ? '' : '\n\n')
      }
      t.insert(start, put)
    }, by)
    return { slot: null }
  }

  // POST {slot} drops a slot of the request: it strips its anchor, keeping
  // the as-is text, removes the slot, and takes the request it was in the
  // text of off after when no other anchor of this request is there.
  app.route('POST', '/api/requests/:id/drop', async ({ req, params, body }) => {
    const { id } = params
    const wt = await app.worktree(id)
    const by = app.viewer(req)
    const slot = String(body.slot ?? '')
    await run(async () => {
      const m = await modelOf(wt)
      const a = anchorOf(m, id, slot)
      await sync.updateRequest(id, async (r, onFail) => {
        const { edit } = await bookbuild()
        if (!r.slots.has(slot)) throw fail(404, `${id} has no slot ${slot}`)
        r.slots.delete(slot)
        if (a?.place.req) {
          const other = a.place.req
          const more = m.anchors.some((x) => x.req === id && x.id !== slot && x.place.req === other)
          if (!more) r.after = r.after.filter((x) => x !== other)
          edit.writeRequest(r)
          await sync.updateRequest(id, (o) => {
            const s = o.slots.get(a.place.slot)
            if (s?.text !== undefined) s.text = edit.dropAnchor(s.text, id, slot)
          }, by, { req: other })
        } else if (a?.place.page) {
          const page = `${BOOKS}/${a.place.page}`
          const abs = wtFile(wt, page)
          const was = await readFile(abs, 'utf8')
          const dropped = edit.dropAnchor(was, id, slot)
          edit.writeRequest(r)
          // Should request.yml fail to write after, the page goes back.
          onFail(() => sync.write(abs, was))
          await sync.write(abs, dropped)
          app.events.emit('page-saved', { id, files: [page], by })
        }
      }, by)
    })
    await sync.dropSlot(id, slot)
    await changed(id)
    return {}
  })

  // POST {slot} re-anchors a stale slot: its anchored becomes the hash of
  // what its anchor encloses now.
  app.route('POST', '/api/requests/:id/reanchor', async ({ req, params, body }) => {
    const { id } = params
    const wt = await app.worktree(id)
    const slot = String(body.slot ?? '')
    await run(async () => {
      const m = await modelOf(wt)
      const a = anchorOf(m, id, slot)
      if (!a) throw fail(404, `${id}'s slot ${slot} has no anchor`)
      const text = a.place.page !== undefined ? m.pages.get(a.place.page) : m.requests.get(a.place.req)?.slots.get(a.place.slot)?.text
      await sync.updateRequest(id, async (r) => {
        const { edit } = await bookbuild()
        const s = r.slots.get(slot)
        if (!s) throw fail(404, `${id} has no slot ${slot}`)
        s.anchored = edit.reanchor(text, id, slot)
      }, app.viewer(req))
    })
    await changed(id)
    return {}
  })

  // POST {book, area, path, title}: New page. It creates the page in the
  // request's directory, at its path under metafore/books/, with its front
  // matter and title, and adds its nav entry to the area's nav.md, after the
  // last entry in the same directory at its depth, as an insert whose slot's
  // text is the link. It returns {file}, the page's path under
  // metafore/books/.
  app.route('POST', '/api/requests/:id/pages', async ({ req, params, body }) => {
    const { id } = params
    const wt = await app.worktree(id)
    const by = app.viewer(req)
    const { book, area = '', path, title } = body
    const c = await app.preview.catalog(id)
    await c.settled()
    const cat = typeof book === 'string' ? c.state(book).catalog : null
    if (!cat) throw new app.HTTPError(400, `no book ${book}`)
    const areas = cat.book.nav.map(areaOf)
    if (!areas.includes(area)) throw new app.HTTPError(400, `${book} has no area ${JSON.stringify(area)}`)
    if (typeof path !== 'string' || !MD_PAGE.test(path) || path.split('/').includes('..') || posix.basename(path) === 'nav.md') {
      throw new app.HTTPError(400, `path ${JSON.stringify(path)}: a page path like dir/name.md`)
    }
    // One line: the title is the page's heading.
    if (typeof title !== 'string' || !title.trim() || /[\r\n]/.test(title)) throw new app.HTTPError(400, 'a new page needs a title, on one line')
    const rel = area ? `${area}/${path}` : path
    const file = `${book}/${rel}`
    if (cat.pages.has(rel) || existsSync(wtFile(wt, `${BOOKS}/${file}`))) throw new app.HTTPError(409, `${file} is a page already`)
    const source = `${dirOf(id)}/${file}`
    const nav = `${BOOKS}/${book}/${cat.book.nav[areas.indexOf(area)]}`
    await run(() => sync.updateRequest(id, async (r, onFail) => {
      const { edit, requests: model } = await bookbuild()
      const slot = edit.nextSlot(r)
      const navAbs = wtFile(wt, nav)
      const hadNav = existsSync(navAbs)
      const before = hadNav ? await readFile(navAbs, 'utf8') : ''
      const lines = before.replace(/\n+$/, '').split('\n').filter((l, i, all) => all.length > 1 || l)
      const items = navItems(lines, area)
      const folder = posix.dirname(rel)
      const last = items.filter((it) => it.target && posix.dirname(it.target) === folder).pop()
      let at = lines.length
      let indent = 0
      let marker = items[0]?.marker ?? '-'
      if (last) {
        // After the entry's children, so the new one is its sibling.
        at = last.i + 1
        for (let j = at; j < lines.length; j++) {
          if (lines[j].trim() === '') continue
          if (indentOf(lines[j]) <= last.indent) break
          at = j + 1
        }
        indent = last.indent
        marker = last.marker
      }
      // A nav entry is a list item holding the insert, which no span of the
      // page's text can take: placeAnchor puts an insert in a line of text or
      // between top-level blocks. Its anchor is read back as the only new one.
      const entry = `${' '.repeat(indent)}${marker} ::mf-insert{req=${/^[\w.-]+$/.test(id) ? id : JSON.stringify(id)} id=${slot}}`
      const text = [...lines.slice(0, at), entry, ...lines.slice(at)].join('\n') + '\n'
      const was = model.findAnchors(before).anchors.length
      const found = model.findAnchors(text)
      const ours = found.anchors.filter((a) => a.req === id && a.id === slot)
      if (found.anchors.length !== was + 1 || ours.length !== 1 || ours[0].kind !== 'insert' || found.problems.length) {
        throw fail(422, `${nav} can't take the page's nav entry there: add it by hand`)
      }
      r.slots.set(slot, { text: `[](${path})` })
      edit.writeRequest(r)
      const abs = wtFile(wt, source)
      // Should request.yml fail to write after, the page and the nav go back.
      const had = existsSync(abs) ? await readFile(abs) : null
      onFail(() => had === null ? rm(abs, { force: true }) : writeFile(abs, had))
      await mkdir(dirname(abs), { recursive: true })
      await writeFile(abs, header(cat.book.name, area, path, title.trim(), new Date().toISOString().slice(0, 10)))
      onFail(() => hadNav ? sync.write(navAbs, before) : rm(navAbs, { force: true }))
      await sync.write(navAbs, text)
    }, by))
    app.events.emit('page-added', { id, files: [source, nav], by })
    await changed(id)
    return { file }
  })

  // POST {file} removes a page (its path under metafore/books/): a page the
  // request adds goes, with its nav entry's slot; a page in the books is
  // listed under removes, with its hash.
  app.route('POST', '/api/requests/:id/remove', async ({ req, params, body }) => {
    const { id } = params
    const wt = await app.worktree(id)
    const by = app.viewer(req)
    const c = await app.preview.catalog(id)
    await c.settled()
    await run(async () => {
      const file = bookPage(body.file)
      if (c.added.get(file) === id) {
        const source = c.source(file)
        const m = await modelOf(wt)
        const entries = m.anchors.filter((a) => a.req === id && a.kind === 'insert' && a.place.page?.endsWith('nav.md') &&
          `${a.place.page.split('/')[0]}/${linkTarget(m.requests.get(id).slots.get(a.id)?.text, posix.dirname(a.place.page.split('/').slice(1).join('/')).replace(/^\.$/, ''))}` === file)
        await sync.updateRequest(id, async (r, onFail) => {
          const { edit } = await bookbuild()
          for (const a of entries) r.slots.delete(a.id)
          edit.writeRequest(r)
          // Should request.yml fail to write after, the navs and the page go back.
          for (const a of entries) {
            const nav = wtFile(wt, `${BOOKS}/${a.place.page}`)
            const was = await readFile(nav, 'utf8')
            onFail(() => sync.write(nav, was))
            await sync.write(nav, edit.dropAnchor(was, id, a.id))
          }
          const abs = wtFile(wt, source)
          const page = existsSync(abs) ? await readFile(abs) : null
          if (page !== null) onFail(() => writeFile(abs, page))
          await rm(abs, { force: true })
        }, by)
        for (const a of entries) await sync.dropSlot(id, a.id)
        await sync.drop(id, wtFile(wt, source))
        app.events.emit('page-removed', { id, files: [source, ...entries.map((a) => `${BOOKS}/${a.place.page}`)], by })
        return
      }
      if (c.added.has(file)) throw fail(422, `${c.added.get(file)} adds ${file}: only it can remove it`)
      const abs = wtFile(wt, `${BOOKS}/${file}`)
      if (!existsSync(abs)) throw fail(404, `${file} is not a page in the books`)
      const text = await readFile(abs, 'utf8')
      await sync.updateRequest(id, async (r) => {
        r.removes.set(file, (await bookbuild()).requests.pageHash(text))
      }, by)
    })
    await changed(id)
    return {}
  })

  // POST {file} restores a page the request removes: it takes it off removes.
  app.route('POST', '/api/requests/:id/restore', async ({ req, params, body }) => {
    const { id } = params
    await app.worktree(id)
    const file = String(body.file ?? '')
    await run(() => sync.updateRequest(id, (r) => {
      if (!r.removes.has(file)) throw fail(404, `${id} doesn't remove ${file}`)
      r.removes.delete(file)
    }, app.viewer(req)))
    await changed(id)
    return {}
  })
}
