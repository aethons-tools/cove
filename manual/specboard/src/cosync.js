// Co-editing (manual-specboard-coediting.md): each open page the request
// adds, and each open slot's text, is a Yjs document, synced to the editors
// over a WebSocket (/sync/<id>/<path> for a page, /sync/<id>/slot/<slot> for
// a slot; the y-websocket protocol), written 500 ms after the last edit (a
// page to its file, a slot to its request's request.yml), and fed the
// session's edits from disk. A page in the books is never typed in: its
// document carries only awareness, everyone's selection on the rendered page.
//
// A document keeps `written`, the text the server last wrote or read, and
// `base`, the document's state when its text was `written`. When the text on
// disk differs from `written`, the session edited it: the difference from
// `written` is applied to a fork of `base` and merged into the document, so
// it lands where the session meant it even with typing in flight.
//
// Every write of a request.yml goes through updateRequest, one at a time per
// request, with the book build's request writer (requests/edit.js).
import { watch } from 'node:fs'
import { access, mkdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { basename, dirname, join } from 'node:path'
import { BOOKS } from './config.js'
import { bookbuild } from './render.js'
import diff from 'fast-diff'
import * as decoding from 'lib0/decoding'
import * as encoding from 'lib0/encoding'
import { WebSocketServer } from 'ws'
import * as awarenessProtocol from 'y-protocols/awareness'
import * as syncProtocol from 'y-protocols/sync'
import * as Y from 'yjs'
import { stateDir, worktree, ymlOf } from './requests.js'

// The y-websocket protocol's message types, and three of the server's own:
// the document's epoch, so an editor that outlived the server's copy of it
// starts over rather than merging its old copy back in, the time of each
// write, and the request's catalog generation, so the screen renders the page
// again when the request's files change.
export const MESSAGE = { sync: 0, awareness: 1, queryAwareness: 3, epoch: 100, saved: 101, changed: 102 }
// WebSocket close codes: the page was removed, or its request closed.
export const REMOVED = 4404
export const CLOSED = 4410

const DISK = Symbol('disk')

// slotKey is the key of a request's slot's document.
const slotKey = (id, slot) => `slot\u0000${id}\u0000${slot}`

export function mount (app) {
  const sync = createSync({ root: app.root, events: app.events, tmpDir: join(stateDir(app.root), 'tmp'), log: app.log, session: app.session, ...app.options.cosync })
  app.cosync = sync
  app.events.on('server', (server) => {
    server.on('upgrade', (req, socket, head) => sync.upgrade(req, socket, head, app))
    server.on('close', () => { sync.close() })
  })
}

// createSync holds the open documents, by key: a page's absolute path, or
// slotKey's. root is the repository the requests' worktrees are in; tmpDir
// is where a write starts, on the worktrees' file system. delay is the quiet
// time before a write; idle, how long a document with no editor stays in
// memory.
export function createSync ({ root, events, tmpDir, session = 'session', log = console.warn, delay = 500, idle = 60_000, settle = 50 }) {
  const pages = new Map()
  // The request.yml files in each request's worktree, its own and those of
  // the requests it writes after: the queue of their writes and the text the
  // server last wrote, by worktree and request.
  const ymls = new Map()
  const ymlOfReq = (id, req = id) => {
    const key = `${id}\u0000${req}`
    if (!ymls.has(key)) ymls.set(key, { queue: Promise.resolve(), written: null })
    return ymls.get(key)
  }
  // merging counts the merges in progress in each request's worktree.
  const merging = new Map()
  let writes = 0
  const dirs = new Map()
  const wss = new WebSocketServer({ noServer: true })

  // watchDir keeps one watcher per directory that holds an open page: a
  // directory watch still sees a file an editor replaces by renaming.
  function watchDir (page) {
    const dir = dirname(page.abs)
    let d = dirs.get(dir)
    if (!d) {
      d = { pages: new Set() }
      d.watcher = watch(dir, (_, name) => {
        for (const p of d.pages) if (!name || basename(p.abs) === name) p.changed()
      }).on('error', (err) => log(`specboard: watching ${dir}: ${err.message}`))
      dirs.set(dir, d)
    }
    d.pages.add(page)
  }
  function unwatchDir (page) {
    const dir = dirname(page.abs)
    const d = dirs.get(dir)
    if (!d) return
    d.pages.delete(page)
    if (!d.pages.size) {
      d.watcher.close()
      dirs.delete(dir)
    }
  }

  // writeAtomic replaces the file at abs in one step, so no reader (git, the
  // catalog, the session) sees it empty or half written; the temporary file
  // is outside the worktree, so no checkpoint commits it.
  async function writeAtomic (abs, text) {
    const tmp = join(tmpDir, `${process.pid}.${++writes}.tmp`)
    try {
      await mkdir(tmpDir, { recursive: true })
      await writeFile(tmp, text)
      await rename(tmp, abs)
    } catch (err) {
      await rm(tmp, { force: true })
      throw err
    }
  }

  // source is how a document reads and writes its text: read() is the text
  // on disk, null when it is gone, or undefined when it can't be read now;
  // write(text) saves it. A page in the books has none: it is never typed in.
  function pageSource (file, abs) {
    if (file.startsWith(`${BOOKS}/`)) return null
    return {
      read: async () => {
        try {
          return await readFile(abs, 'utf8')
        } catch (err) {
          if (err.code === 'ENOENT') return null
          throw err
        }
      },
      write: (text) => writeAtomic(abs, text),
    }
  }
  function slotSource (id, slot, abs) {
    return {
      read: async () => {
        let text
        try {
          text = await readFile(abs, 'utf8')
        } catch (err) {
          if (err.code === 'ENOENT') return null
          throw err
        }
        const { request, problems } = (await bookbuild()).requests.parseRequest(id, text)
        // A request.yml the session is part way through writing waits.
        if (!request || problems.length) return undefined
        return request.slots.get(slot)?.text ?? null
      },
      write: (text, by) => sync.updateRequest(id, (r) => {
        const s = r.slots.get(slot)
        if (!s) throw Object.assign(new Error(`slot ${slot} is gone`), { gone: true })
        s.text = text
      }, by),
      // A write of request.yml the server made, which it credited already.
      own: async () => {
        try {
          return (await readFile(abs, 'utf8')) === ymlOfReq(id).written
        } catch {
          return false
        }
      },
    }
  }

  async function load (id, file, abs, { key = abs, slot = null } = {}) {
    const source = slot === null ? pageSource(file, abs) : slotSource(id, slot, abs)
    const text = source ? await source.read() : ''
    if (text == null) throw Object.assign(new Error(slot === null ? `no file ${file}` : `no slot ${slot} in ${file}`), { code: 'ENOENT' })
    const doc = new Y.Doc()
    doc.getText('text').insert(0, text)
    const page = {
      id,
      file,
      abs,
      key,
      slot,
      source,
      doc,
      text: doc.getText('text'),
      awareness: new awarenessProtocol.Awareness(doc),
      epoch: Math.random().toString(36).slice(2),
      conns: new Map(),
      written: text,
      base: Y.encodeStateAsUpdate(doc),
      by: new Set(),
      queue: Promise.resolve(),
      closed: false,
      closeCode: REMOVED,
      gone: false,
      timer: null,
      idleTimer: null,
      settleTimer: null,
    }
    // Only one disk read or write runs at a time, so a write never reads
    // back as the session's edit.
    page.run = (fn) => (page.queue = page.queue.then(fn).catch((err) => log(`specboard: ${file}: ${err.message}`)))
    page.changed = () => {
      clearTimeout(page.settleTimer)
      page.settleTimer = setTimeout(() => page.run(() => readDisk(page)), settle)
    }
    page.awareness.setLocalState(null)
    doc.on('update', (update, origin) => {
      const conn = page.conns.get(origin)
      if (conn) page.by.add(conn.user)
      const enc = encoding.createEncoder()
      encoding.writeVarUint(enc, MESSAGE.sync)
      syncProtocol.writeUpdate(enc, update)
      const msg = encoding.toUint8Array(enc)
      for (const ws of page.conns.keys()) if (ws !== origin) send(ws, msg)
      if (!page.source) return
      clearTimeout(page.timer)
      page.timer = setTimeout(() => page.run(() => write(page)), delay)
    })
    page.awareness.on('update', ({ added, updated, removed }, origin) => {
      const conn = page.conns.get(origin)
      if (conn) {
        for (const id of added) conn.ids.add(id)
        for (const id of removed) conn.ids.delete(id)
      }
      const changed = [...added, ...updated, ...removed]
      const enc = encoding.createEncoder()
      encoding.writeVarUint(enc, MESSAGE.awareness)
      encoding.writeVarUint8Array(enc, awarenessProtocol.encodeAwarenessUpdate(page.awareness, changed))
      const msg = encoding.toUint8Array(enc)
      // To everyone, the sender too: it keeps a quiet connection alive.
      for (const ws of page.conns.keys()) send(ws, msg)
    })
    if (source) watchDir(page)
    return page
  }

  // readDisk merges a change on disk that the server did not write.
  async function readDisk (page) {
    if (page.closed || !page.source) return
    const disk = await page.source.read()
    if (disk === undefined) return
    if (disk === null) {
      // A slot that is gone from request.yml closes in every editor.
      if (page.slot !== null) return close(page, REMOVED, 'the slot was dropped')
      // A file that is gone (removed, or renamed away) is not written back.
      page.gone = true
      return
    }
    page.gone = false
    if (disk === page.written) return
    const fork = new Y.Doc()
    Y.applyUpdate(fork, page.base)
    const before = Y.encodeStateVector(fork)
    const text = fork.getText('text')
    fork.transact(() => {
      let at = 0
      for (const [op, s] of diff(page.written, disk)) {
        if (op === diff.DELETE) {
          text.delete(at, s.length)
        } else {
          if (op === diff.INSERT) text.insert(at, s)
          at += s.length
        }
      }
    })
    Y.applyUpdate(page.doc, Y.encodeStateAsUpdate(fork, before), DISK)
    page.written = disk
    page.base = Y.encodeStateAsUpdate(fork)
    fork.destroy()
    // A merge the checkpoints made is no one's edit, and the server's own
    // write of request.yml was credited when it was made.
    if (!merging.has(page.id) && !(await page.source.own?.())) events.emit('page-saved', { id: page.id, files: [page.file], by: session })
  }

  // write saves the document's text when it differs from the file.
  async function write (page) {
    clearTimeout(page.timer)
    page.timer = null
    await readDisk(page)
    if (page.closed || page.gone) return
    const text = page.text.toString()
    if (text === page.written) return
    const base = Y.encodeStateAsUpdate(page.doc)
    const names = [...page.by]
    try {
      await page.source.write(text, names[0] ?? session)
    } catch (err) {
      if (!err.gone) throw err
      return close(page, REMOVED, 'the slot was dropped')
    }
    page.written = text
    page.base = base
    page.by.clear()
    const at = new Date().toISOString()
    const enc = encoding.createEncoder()
    encoding.writeVarUint(enc, MESSAGE.saved)
    encoding.writeVarString(enc, at)
    const msg = encoding.toUint8Array(enc)
    for (const ws of page.conns.keys()) send(ws, msg)
    // One event for each editor since the last write (a slot's first
    // editor was credited by its write of request.yml).
    for (const by of page.slot === null ? names : names.slice(1)) events.emit('page-saved', { id: page.id, files: [page.file], by })
  }

  // close unloads a document and closes its editors with code.
  function close (page, code, why) {
    page.closeCode = code
    unload(page)
    for (const ws of page.conns.keys()) ws.close(code, why)
  }

  function send (ws, msg) {
    if (ws.readyState !== ws.OPEN) return
    ws.send(msg, (err) => { if (err) ws.close() })
  }

  function unload (page) {
    page.closed = true
    clearTimeout(page.timer)
    clearTimeout(page.idleTimer)
    clearTimeout(page.settleTimer)
    if (page.source) unwatchDir(page)
    pages.delete(page.key)
    page.awareness.destroy()
    page.doc.destroy()
  }

  // release lets a page with no editor go after the idle time.
  function release (page) {
    if (page.conns.size || page.closed) return
    clearTimeout(page.idleTimer)
    page.idleTimer = setTimeout(async () => {
      await flush(page)
      if (!page.conns.size) unload(page)
    }, idle)
  }

  // flush writes what is pending now.
  const flush = (page) => page.run(() => write(page))

  // The checkpoints merge origin's commits into a worktree between
  // 'merging' and 'merged': what that changes on disk is applied to the
  // open pages but credited to no one.
  events.on('merging', ({ id }) => merging.set(id, (merging.get(id) || 0) + 1))
  events.on('merged', ({ id }) => {
    setTimeout(async () => {
      for (const p of [...pages.values()]) {
        const page = await p.catch(() => null)
        if (page?.id === id) {
          await new Promise((resolve) => setTimeout(resolve, settle))
          await page.queue
        }
      }
      const n = merging.get(id) - 1
      if (n > 0) merging.set(id, n)
      else merging.delete(id)
    }, settle)
  })

  // opened is the document at key, loaded with load if no one has it open.
  async function opened (key, load) {
    if (!pages.has(key)) {
      const loading = load()
      pages.set(key, loading)
      loading.catch(() => pages.delete(key))
    }
    const page = await pages.get(key)
    clearTimeout(page.idleTimer)
    return page
  }

  const sync = {
    // loaded is how many documents are in memory.
    get loaded () { return pages.size },

    // open is the document of the page at abs (file names it in the
    // worktree), loaded from disk if no one has it open.
    async open (id, { file, abs }) {
      return opened(abs, () => load(id, file, abs))
    },

    // openSlot is the document of a request's slot's text.
    async openSlot (id, slot) {
      const abs = join(worktree(root, id), ...ymlOf(id).split('/'))
      const key = slotKey(id, slot)
      return opened(key, () => load(id, ymlOf(id), abs, { key, slot: String(slot) }))
    },

    // pageAt is the page at `at` ({abs}) if it is in memory, else null.
    async pageAt (at) {
      const page = await pages.get(at.abs)?.catch(() => null)
      return page && !page.closed ? page : null
    },

    // updateRequest changes a request.yml in request id's worktree, id's own
    // or, given req, another request's: it reads it, lets fn change the
    // request (model.js's parseRequest's shape) or throw, and writes it whole
    // with the request writer, credited to by. Writes of one file run one at
    // a time. It refuses a request.yml with format errors, which the session
    // must fix first. The open slots of the request take what changed. fn's
    // second argument, onFail(undo), takes back a file fn wrote: should fn
    // or the write of request.yml then fail, each undo runs, last first,
    // before the next write of the file starts.
    updateRequest (id, fn, by = session, { req = id } = {}) {
      const yml = ymlOfReq(id, req)
      const run = yml.queue.then(async () => {
        const { edit, requests: model } = await bookbuild()
        const abs = join(worktree(root, id), ...ymlOf(req).split('/'))
        let before
        try {
          before = await readFile(abs, 'utf8')
        } catch (err) {
          if (err.code === 'ENOENT') throw Object.assign(new Error(`no request ${req}`), { status: 404 })
          throw err
        }
        const { request, problems } = model.parseRequest(req, before)
        if (!request || problems.length) throw Object.assign(new Error(`${ymlOf(req)} has format errors: ${problems.map((p) => p.message).join('; ')}`), { status: 409 })
        const undos = []
        let out
        try {
          out = await fn(request, (undo) => { undos.push(undo) })
          const text = edit.writeRequest(request)
          if (text !== before) {
            await writeAtomic(abs, text)
            yml.written = text
            events.emit('page-saved', { id, files: [ymlOf(req)], by })
          }
        } catch (err) {
          for (const undo of undos.reverse()) await Promise.resolve().then(undo).catch((e) => log(`specboard: taking back a write for ${ymlOf(req)}: ${e.message}`))
          throw err
        }
        for (const p of [...pages.values()]) {
          const page = await p.catch(() => null)
          if (page?.id === id && page.slot !== null && page.abs === abs) page.changed()
        }
        return out
      })
      yml.queue = run.catch(() => {})
      return run
    },

    // write replaces a file of a worktree in one step: the anchors the
    // server places in a page in the books.
    write: (abs, text) => writeAtomic(abs, text),

    // edit changes the text of the page at `at` ({file, abs}) as by: fn gets
    // its Y.Text. Its editors see the change, and it is written at once.
    async edit (id, at, fn, by) {
      const page = await sync.open(id, at)
      try {
        page.doc.transact(() => fn(page.text))
        page.by.add(by)
        await flush(page)
      } finally {
        release(page)
      }
    },

    // notify tells the editors of a request's documents that its catalog
    // read its files again, as generation.
    async notify (id, generation) {
      const enc = encoding.createEncoder()
      encoding.writeVarUint(enc, MESSAGE.changed)
      encoding.writeVarUint(enc, generation)
      const msg = encoding.toUint8Array(enc)
      for (const p of [...pages.values()]) {
        const page = await p.catch(() => null)
        if (page?.id === id) for (const ws of page.conns.keys()) send(ws, msg)
      }
    },

    // connect serves one editor's WebSocket on a page; user names it.
    connect (ws, page, user) {
      const conn = { user, ids: new Set() }
      page.conns.set(ws, conn)
      clearTimeout(page.idleTimer)
      ws.binaryType = 'arraybuffer'
      ws.on('message', (data) => {
        try {
          const dec = decoding.createDecoder(new Uint8Array(data))
          const enc = encoding.createEncoder()
          switch (decoding.readVarUint(dec)) {
            case MESSAGE.sync:
              encoding.writeVarUint(enc, MESSAGE.sync)
              syncProtocol.readSyncMessage(dec, enc, page.doc, ws)
              if (encoding.length(enc) > 1) send(ws, encoding.toUint8Array(enc))
              break
            case MESSAGE.awareness:
              awarenessProtocol.applyAwarenessUpdate(page.awareness, decoding.readVarUint8Array(dec), ws)
              break
            case MESSAGE.queryAwareness:
              encoding.writeVarUint(enc, MESSAGE.awareness)
              encoding.writeVarUint8Array(enc, awarenessProtocol.encodeAwarenessUpdate(page.awareness, [...page.awareness.getStates().keys()]))
              send(ws, encoding.toUint8Array(enc))
              break
          }
        } catch (err) {
          log(`specboard: ${page.file}: a bad sync message from ${user}: ${err.message}`)
          ws.close()
        }
      })
      ws.on('close', () => {
        awarenessProtocol.removeAwarenessStates(page.awareness, [...conn.ids], null)
        page.conns.delete(ws)
        release(page)
      })

      let enc = encoding.createEncoder()
      encoding.writeVarUint(enc, MESSAGE.epoch)
      encoding.writeVarString(enc, page.epoch)
      send(ws, encoding.toUint8Array(enc))
      enc = encoding.createEncoder()
      encoding.writeVarUint(enc, MESSAGE.sync)
      syncProtocol.writeSyncStep1(enc, page.doc)
      send(ws, encoding.toUint8Array(enc))
      const states = [...page.awareness.getStates().keys()]
      if (states.length) {
        enc = encoding.createEncoder()
        encoding.writeVarUint(enc, MESSAGE.awareness)
        encoding.writeVarUint8Array(enc, awarenessProtocol.encodeAwarenessUpdate(page.awareness, states))
        send(ws, encoding.toUint8Array(enc))
      }
    },

    // upgrade takes a WebSocket to /sync/<id>/<path>.
    async upgrade (req, socket, head, app) {
      const refuse = (status, text) => {
        socket.end(`HTTP/1.1 ${status} ${text}\r\nconnection: close\r\ncontent-length: 0\r\n\r\n`)
      }
      // A browser on another site may not open one. Jam's preview proxy
      // checks this too, and keeps the Host.
      if (req.headers.origin) {
        let host
        try {
          host = new URL(req.headers.origin).host
        } catch {}
        if (host !== req.headers.host) return refuse(403, 'Forbidden')
      }
      const m = /^\/sync\/([^/]+)\/(.+)$/.exec(new URL(req.url, 'http://specboard').pathname)
      if (!m) return refuse(404, 'Not Found')
      let id, at, slot
      try {
        id = decodeURIComponent(m[1])
        const rest = decodeURIComponent(m[2])
        const s = /^slot\/([^/]+)$/.exec(rest)
        if (s) {
          // A slot of the request: its document is request.yml's slot text.
          await app.worktree(id)
          slot = s[1]
          at = { slot }
        } else {
          at = await app.page(id, rest)
          await access(at.abs)
        }
      } catch (err) {
        if (err.code === 'ENOENT') return refuse(404, 'Not Found')
        return refuse(err.status || 400, err.status === 404 ? 'Not Found' : 'Bad Request')
      }
      // The page loads once the handshake is done, so a failed one holds nothing.
      wss.handleUpgrade(req, socket, head, async (ws) => {
        // The editor speaks first: hold what it says until the page is open.
        const early = []
        const hold = (data) => early.push(data)
        ws.on('message', hold)
        let page
        try {
          page = slot !== undefined ? await sync.openSlot(id, slot) : await sync.open(id, at)
        } catch (err) {
          if (err.code !== 'ENOENT') log(`specboard: opening ${at.file ?? `slot ${slot}`}: ${err.message}`)
          return ws.close(REMOVED, 'no such page')
        }
        ws.off('message', hold)
        // Removed or closed while it loaded.
        if (page.closed) return ws.close(page.closeCode, 'the page was closed')
        // The editor left while it loaded.
        if (ws.readyState !== ws.OPEN) return release(page)
        sync.connect(ws, page, app.viewer(req))
        for (const data of early) ws.emit('message', data)
      })
    },

    // flush writes the pending edits of a request's pages (or of all).
    async flush (id) {
      for (const p of [...pages.values()]) {
        const page = await p.catch(() => null)
        if (page && (id === undefined || page.id === id)) await flush(page)
      }
    },

    // drop closes a request's documents without writing, telling their
    // editors with the close code CLOSED; or, given abs, the page there, with
    // REMOVED.
    async drop (id, abs) {
      for (const p of [...pages.values()]) {
        const page = await p.catch(() => null)
        if (!page || page.id !== id || (abs !== undefined && (page.abs !== abs || page.slot !== null))) continue
        if (abs === undefined) close(page, CLOSED, 'the request was closed')
        else close(page, REMOVED, 'the page was removed')
      }
      if (abs === undefined) for (const k of ymls.keys()) if (k.startsWith(`${id}\u0000`)) ymls.delete(k)
    },

    // dropSlot closes a slot's document without writing, telling its editors
    // with REMOVED.
    async dropSlot (id, slot) {
      const page = await pages.get(slotKey(id, slot))?.catch(() => null)
      if (page) close(page, REMOVED, 'the slot was dropped')
    },

    // close writes what is pending and closes every page.
    async close () {
      await sync.flush()
      for (const p of [...pages.values()]) {
        const page = await p.catch(() => null)
        if (!page) continue
        unload(page)
        for (const ws of page.conns.keys()) ws.terminate()
      }
      wss.close()
    },
  }
  return sync
}
