// Comments: line comments anchored to their text, kept in
// .specboard/comments/<topic>.json, posted to the topic's conversation with
// post() (jam.js), and listed by `just specboard pending` until the session
// marks them seen (.specboard/seen/<topic>.json).
//
// A comment holds two Yjs relative positions, the start of its first line
// and the end of its last, in the page's document of the epoch it names
// (cosync.js), so it moves with every edit to that document. It also keeps
// its lines and their text as they last were: a document loaded again from
// disk (a restart, or a page let go when idle) has a new epoch, and the
// comment finds its text there again, nearest its old lines.
import { existsSync } from 'node:fs'
import { mkdir, readFile, rename, writeFile } from 'node:fs/promises'
import { join } from 'node:path'
import * as Y from 'yjs'
import { commentsFile } from './checkpoints.js'
import { git } from './git.js'
import * as topics from './topics.js'

// How long after an edit the comments of a page take their new lines.
export const SETTLE = 300

const seenFile = (root, topic) => join(topics.stateDir(root), 'seen', `${topic}.json`)

const fail = (status, message) => Object.assign(new Error(message), { status })

// lines is how a post or `pending` names a comment's lines: 3, or 3-5.
export const lines = (c) => c.from === c.to ? `${c.from}` : `${c.from}-${c.to}`

// load reads a topic's comments; a missing file is none.
export async function load (root, topic) {
  try {
    const data = JSON.parse(await readFile(commentsFile(root, topic), 'utf8'))
    return { next: data.next || 1, comments: data.comments || [] }
  } catch (err) {
    if (err.code === 'ENOENT') return { next: 1, comments: [] }
    throw err
  }
}

let writes = 0
async function save (root, topic, data) {
  const file = commentsFile(root, topic)
  await mkdir(join(topics.stateDir(root), 'comments'), { recursive: true })
  // In one step, so a checkpoint pushing the file never reads half of it.
  const tmp = `${file}.${process.pid}.${++writes}.tmp`
  await writeFile(tmp, JSON.stringify(data, null, 2) + '\n')
  await rename(tmp, file)
}

// lineAt is the 1-based line of index in text.
function lineAt (text, index) {
  let n = 1
  for (let i = text.indexOf('\n'); i !== -1 && i < index; i = text.indexOf('\n', i + 1)) n++
  return n
}

// lineStarts is the index each line of text starts at.
function lineStarts (text) {
  const out = [0]
  for (let i = text.indexOf('\n'); i !== -1; i = text.indexOf('\n', i + 1)) out.push(i + 1)
  return out
}

// span is the text of lines from..to, without the last newline, and where
// it starts and ends.
function span (text, from, to) {
  const starts = lineStarts(text)
  const start = starts[from - 1]
  const end = to < starts.length ? starts[to] - 1 : text.length
  return { start, end, quote: text.slice(start, end) }
}

// anchor points c at lines from..to of the page's document.
function anchor (c, page, from, to) {
  const text = page.text.toString()
  const n = lineStarts(text).length
  from = Math.min(Math.max(1, from), n)
  to = Math.min(Math.max(from, to), n)
  const { start, end, quote } = span(text, from, to)
  c.epoch = page.epoch
  // The start sticks to the character after it, the end to the one before,
  // so text typed just outside the lines stays outside.
  c.start = Y.relativePositionToJSON(Y.createRelativePositionFromTypeIndex(page.text, start))
  c.end = Y.relativePositionToJSON(Y.createRelativePositionFromTypeIndex(page.text, end, -1))
  Object.assign(c, { from, to, quote })
}

// locate is c's lines in the page's document now; null when c is anchored
// in another epoch.
function locate (c, page) {
  if (c.epoch !== page.epoch) return null
  const at = (json) => Y.createAbsolutePositionFromRelativePosition(Y.createRelativePositionFromJSON(json), page.doc)
  const start = at(c.start)
  const end = at(c.end)
  if (!start || !end) return null
  const text = page.text.toString()
  const from = lineAt(text, start.index)
  const to = Math.max(from, lineAt(text, end.index))
  return { from, to, quote: span(text, from, to).quote }
}

// reanchor finds c's text in a document of another epoch: the place it
// occurs at the start of a line nearest its old lines, or else its old
// line numbers.
function reanchor (c, page) {
  const text = page.text.toString()
  const starts = lineStarts(text)
  let best = null
  if (c.quote) {
    for (let i = text.indexOf(c.quote); i !== -1; i = text.indexOf(c.quote, i + 1)) {
      if (i !== 0 && text[i - 1] !== '\n') continue
      const from = lineAt(text, i)
      if (!best || Math.abs(from - c.from) < Math.abs(best - c.from)) best = from
    }
  }
  const from = best ?? c.from
  const to = from + (c.to - c.from)
  anchor(c, page, from, Math.min(to, starts.length))
}

// create makes the comments of the repository at root. post(to, text)
// sends to a conversation.
export function create ({ root, post, log = console.warn }) {
  const locks = new Map()
  // locked runs fn after the topic's earlier change to its comments.
  const locked = (topic, fn) => {
    const run = (locks.get(topic) || Promise.resolve()).then(fn)
    locks.set(topic, run.catch(() => {}))
    return run
  }

  // follow re-anchors the comments of a page whose document just loaded,
  // and keeps their lines in step with its edits.
  const follow = (page) => {
    let timer = null
    const settle = () => locked(page.topic, async () => {
      const data = await load(root, page.topic)
      let changed = false
      for (const c of data.comments) {
        if (c.file !== page.file || page.doc.isDestroyed) continue
        const now = locate(c, page)
        if (!now) {
          reanchor(c, page)
          changed = true
        } else if (now.from !== c.from || now.to !== c.to || now.quote !== c.quote) {
          Object.assign(c, now)
          changed = true
        }
      }
      if (changed) await save(root, page.topic, data)
    }).catch((err) => log(`specboard: ${page.topic}: comments on ${page.file}: ${err.message}`))
    page.doc.on('update', () => {
      clearTimeout(timer)
      timer = setTimeout(settle, SETTLE)
      timer.unref?.()
    })
    page.doc.on('destroy', () => clearTimeout(timer))
    return settle()
  }

  // postFor sends a person's comment or reply to the topic's conversation
  // once; a failure is returned, not retried, and `pending` still lists it.
  const postFor = async (topic, by, c, text) => {
    const to = await topics.conversation(root, topic)
    if (!to) return `${topic} has no conversation to post to`
    try {
      await post(to, `${by} on ${c.file}:${lines(c)}: ${text}`)
      return null
    } catch (err) {
      return `posting to ${to}: ${err.message}`
    }
  }

  // add makes a comment on the lines between two relative positions in the
  // page's document (the epoch the editor had); by names the person.
  const add = async (topic, page, { epoch, start, end, text }, by) => {
    text = String(text ?? '').trim()
    if (!text) throw fail(400, 'a comment needs text')
    if (!page || page.epoch !== epoch) throw fail(409, 'the page reloaded; comment again')
    const c = await locked(topic, async () => {
      const data = await load(root, topic)
      const c = { id: `c${data.next}`, n: data.next, file: page.file, by, at: new Date().toISOString(), text, resolved: null, replies: [], epoch, start, end }
      let at = null
      try {
        at = locate(c, page)
      } catch {}
      if (!at) throw fail(400, 'the comment\'s lines are not in the page')
      Object.assign(c, at)
      data.next++
      data.comments.push(c)
      await save(root, topic, data)
      return c
    })
    return { comment: c, error: await postFor(topic, by, c, text) }
  }

  // reply adds a reply to comment id; the session's is not posted.
  const reply = async (topic, id, text, by, { fromSession = false } = {}) => {
    text = String(text ?? '').trim()
    if (!text) throw fail(400, 'a reply needs text')
    const c = await locked(topic, async () => {
      const data = await load(root, topic)
      const c = data.comments.find((c) => c.id === id)
      if (!c) throw fail(404, `${topic} has no comment ${id}`)
      c.replies.push({ n: data.next++, by, at: new Date().toISOString(), text, ...(fromSession && { session: true }) })
      await save(root, topic, data)
      return c
    })
    return { comment: c, error: fromSession ? null : await postFor(topic, by, c, text) }
  }

  // resolve closes comment id's thread.
  const resolve = (topic, id, by) => locked(topic, async () => {
    const data = await load(root, topic)
    const c = data.comments.find((c) => c.id === id)
    if (!c) throw fail(404, `${topic} has no comment ${id}`)
    c.resolved ??= { by, at: new Date().toISOString() }
    await save(root, topic, data)
    return { comment: c }
  })

  return { follow, add, reply, resolve }
}

export function mount (app) {
  const cm = create({ root: app.root, post: (to, text) => app.post(to, text), log: app.log })
  app.comments = cm
  app.events.on('page-loaded', (page) => { cm.follow(page) })
  // A request from the session (`just specboard reply`) comes over loopback
  // with x-specboard-by and without the preview's X-Jam-User.
  const fromSession = (req) => !req.headers['x-jam-user'] && req.headers['x-specboard-by'] === 'session'
  // The page's document, if an editor has it open.
  const doc = async (topic, file) => app.cosync.pageAt(await app.page(topic, file))

  app.route('GET', '/api/topics/:topic/comments', async ({ params, query }) => {
    await app.worktree(params.topic)
    const file = query.get('file')
    const { comments } = await load(app.root, params.topic)
    return { comments: file ? comments.filter((c) => c.file === file) : comments }
  })
  app.route('POST', '/api/topics/:topic/comments', async ({ req, params, body }) => {
    const page = await doc(params.topic, body.file)
    return cm.add(params.topic, page, body, app.viewer(req))
  })
  app.route('POST', '/api/topics/:topic/comments/:id/replies', async ({ req, params, body }) => {
    await app.worktree(params.topic)
    const session = fromSession(req)
    return cm.reply(params.topic, params.id, body.text, session ? app.session : app.viewer(req), { fromSession: session })
  })
  app.route('POST', '/api/topics/:topic/comments/:id/resolve', async ({ req, params }) => {
    await app.worktree(params.topic)
    return cm.resolve(params.topic, params.id, fromSession(req) ? app.session : app.viewer(req))
  })
}

// news is each comment and reply by a person in the topic that the session
// has not marked seen, oldest first.
function news (data, seen) {
  const out = []
  for (const c of data.comments) {
    if (c.n > seen) out.push({ n: c.n, id: c.id, by: c.by, c, text: c.text })
    for (const r of c.replies) if (r.n > seen && !r.session) out.push({ n: r.n, id: c.id, by: r.by, c, text: r.text })
  }
  return out.sort((a, b) => a.n - b.n)
}

async function readSeen (root, topic) {
  try {
    return JSON.parse(await readFile(seenFile(root, topic), 'utf8'))
  } catch {
    return { n: 0, commit: null }
  }
}

// pending is what waits for the session in each open topic: each comment
// and reply by a person it has not marked seen, and the commit it last saw
// (when it never marked any, where the topic branched from goal), as lines
// for `just specboard pending`.
export async function pending (root) {
  const out = []
  for (const { topic } of await topics.list(root)) {
    const data = await load(root, topic)
    const seen = await readSeen(root, topic)
    const items = news(data, seen.n)
    if (!items.length) continue
    for (const it of items) {
      const reply = it.c.n !== it.n ? ' (a reply)' : ''
      out.push(`${topic} ${it.id}${reply}: ${it.by} on ${it.c.file}:${lines(it.c)}: ${it.text.replace(/\s+/g, ' ')}`)
    }
    const wt = topics.worktree(root, topic)
    const { goal } = await topics.configOf(root, topic)
    const commit = seen.commit || await git(wt, 'merge-base', 'HEAD', `origin/${goal}`).catch(() => null)
    const last = items.at(-1).n
    out.push(`${topic}: the session last saw ${commit ? commit.slice(0, 12) : 'nothing'}` +
      (commit ? ` (what changed since: git -C ${wt} diff ${commit.slice(0, 12)})` : '') +
      `; answer with just specboard reply ${topic} <id> <text>, then run just specboard seen ${topic} ${last}`)
  }
  return out
}

// seen marks the topic's comments and replies up to n (all, when not
// given) seen, and its commit now as the one the session last saw.
export async function seen (root, topic, n) {
  if (!topics.TOPIC.test(topic || '') || !existsSync(topics.worktree(root, topic))) throw new Error(`no open topic ${topic}`)
  const data = await load(root, topic)
  const before = await readSeen(root, topic)
  const upTo = Math.max(before.n, Math.min(n ?? Infinity, data.next - 1))
  const commit = await git(topics.worktree(root, topic), 'rev-parse', 'HEAD')
  await mkdir(join(topics.stateDir(root), 'seen'), { recursive: true })
  await writeFile(seenFile(root, topic), JSON.stringify({ n: upTo, commit }, null, 2) + '\n')
  return { n: upTo, commit }
}
