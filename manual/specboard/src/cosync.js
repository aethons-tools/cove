// Co-editing: each open page is a Yjs document, synced to the editors over a
// WebSocket (/sync/<topic>/<path>, the y-websocket protocol), written to the
// file 500 ms after the last edit, and fed the session's edits from disk.
//
// A page keeps `written`, the text the server last wrote or read, and `base`,
// the document's state when its text was `written`. When the file on disk
// differs from `written`, the session edited it: the difference from
// `written` is applied to a fork of `base` and merged into the document, so
// it lands where the session meant it even with typing in flight.
import { watch } from 'node:fs'
import { access, mkdir, readFile, rename, rm, writeFile } from 'node:fs/promises'
import { basename, dirname, join } from 'node:path'
import diff from 'fast-diff'
import * as decoding from 'lib0/decoding'
import * as encoding from 'lib0/encoding'
import { WebSocketServer } from 'ws'
import * as awarenessProtocol from 'y-protocols/awareness'
import * as syncProtocol from 'y-protocols/sync'
import * as Y from 'yjs'
import { stateDir } from './topics.js'

// The y-websocket protocol's message types, and two of the server's own: the
// document's epoch, so an editor that outlived the server's copy of it starts
// over rather than merging its old copy back in, and the time of each write.
export const MESSAGE = { sync: 0, awareness: 1, queryAwareness: 3, epoch: 100, saved: 101 }
// WebSocket close codes: the page was removed, or its topic closed.
export const REMOVED = 4404
export const CLOSED = 4410

const DISK = Symbol('disk')

export function mount (app) {
  const sync = createSync({ events: app.events, tmpDir: join(stateDir(app.root), 'tmp'), log: app.log, session: app.session, ...app.options.cosync })
  app.cosync = sync
  app.events.on('server', (server) => {
    server.on('upgrade', (req, socket, head) => sync.upgrade(req, socket, head, app))
    server.on('close', () => { sync.close() })
  })
}

// createSync holds the open pages. tmpDir is where a write starts, on the
// worktrees' file system. delay is the quiet time before a write;
// idle, how long a page with no editor stays in memory.
export function createSync ({ events, tmpDir, session = 'session', log = console.warn, delay = 500, idle = 60_000, settle = 50 }) {
  const pages = new Map()
  // merging counts the merges in progress in each topic's worktree.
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

  async function load (topic, file, abs) {
    const text = await readFile(abs, 'utf8')
    const doc = new Y.Doc()
    doc.getText('text').insert(0, text)
    const page = {
      topic,
      file,
      abs,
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
    watchDir(page)
    // The comments anchor to the document (comments.js).
    events.emit('page-loaded', page)
    return page
  }

  // readDisk merges a change to the file that the server did not write.
  async function readDisk (page) {
    if (page.closed) return
    let disk
    try {
      disk = await readFile(page.abs, 'utf8')
    } catch (err) {
      // A file that is gone (removed, or renamed away) is not written back.
      if (err.code === 'ENOENT') {
        page.gone = true
        return
      }
      throw err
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
    // A merge the checkpoints made is no one's edit.
    if (!merging.has(page.topic)) events.emit('page-saved', { topic: page.topic, files: [page.file], by: session })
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
    // In one step, so no reader (git, the catalog, the session) sees an
    // empty or half-written page; the temporary file is outside the
    // worktree, so no checkpoint commits it.
    const tmp = join(tmpDir, `${process.pid}.${++writes}.adoc.tmp`)
    try {
      await mkdir(tmpDir, { recursive: true })
      await writeFile(tmp, text)
      await rename(tmp, page.abs)
    } catch (err) {
      await rm(tmp, { force: true })
      throw err
    }
    page.written = text
    page.base = base
    const names = [...page.by]
    page.by.clear()
    const at = new Date().toISOString()
    const enc = encoding.createEncoder()
    encoding.writeVarUint(enc, MESSAGE.saved)
    encoding.writeVarString(enc, at)
    const msg = encoding.toUint8Array(enc)
    for (const ws of page.conns.keys()) send(ws, msg)
    // One event for each editor since the last write.
    for (const by of names) events.emit('page-saved', { topic: page.topic, files: [page.file], by })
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
    unwatchDir(page)
    pages.delete(page.abs)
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
  events.on('merging', ({ topic }) => merging.set(topic, (merging.get(topic) || 0) + 1))
  events.on('merged', ({ topic }) => {
    setTimeout(async () => {
      for (const p of [...pages.values()]) {
        const page = await p.catch(() => null)
        if (page?.topic === topic) {
          await new Promise((resolve) => setTimeout(resolve, settle))
          await page.queue
        }
      }
      const n = merging.get(topic) - 1
      if (n > 0) merging.set(topic, n)
      else merging.delete(topic)
    }, settle)
  })

  const sync = {
    // loaded is how many pages are in memory.
    get loaded () { return pages.size },

    // open is the document of the page at abs (file names it in the
    // worktree), loaded from disk if no one has it open.
    async open (topic, { file, abs }) {
      if (!pages.has(abs)) {
        const loading = load(topic, file, abs)
        pages.set(abs, loading)
        loading.catch(() => pages.delete(abs))
      }
      const page = await pages.get(abs)
      clearTimeout(page.idleTimer)
      return page
    },

    // pageAt is the page at `at` ({abs}) if it is in memory, else null.
    async pageAt (at) {
      const page = await pages.get(at.abs)?.catch(() => null)
      return page && !page.closed ? page : null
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

    // upgrade takes a WebSocket to /sync/<topic>/<path>.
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
      let topic, at
      try {
        topic = decodeURIComponent(m[1])
        at = await app.page(topic, decodeURIComponent(m[2]))
        await access(at.abs)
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
          page = await sync.open(topic, at)
        } catch (err) {
          log(`specboard: opening ${at.file}: ${err.message}`)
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

    // flush writes the pending edits of a topic's pages (or of all).
    async flush (topic) {
      for (const p of [...pages.values()]) {
        const page = await p.catch(() => null)
        if (page && (topic === undefined || page.topic === topic)) await flush(page)
      }
    },

    // drop closes a topic's pages without writing, telling their editors
    // with the close code CLOSED; or, given abs, the page there, with REMOVED.
    async drop (topic, abs) {
      for (const p of [...pages.values()]) {
        const page = await p.catch(() => null)
        if (!page || page.topic !== topic || (abs !== undefined && page.abs !== abs)) continue
        page.closeCode = abs === undefined ? CLOSED : REMOVED
        unload(page)
        for (const ws of page.conns.keys()) {
          if (abs === undefined) ws.close(CLOSED, 'the topic was closed')
          else ws.close(REMOVED, 'the page was removed')
        }
      }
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
