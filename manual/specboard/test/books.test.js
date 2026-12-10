import assert from 'node:assert/strict'
import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import * as books from '../src/books.js'
import * as topics from '../src/topics.js'
import { FILES, fixture } from './fixture.js'

async function topic (t) {
  const { root } = fixture(t)
  await topics.open(root, { topic: 'x', title: 'X' }, { log: () => {} })
  return topics.worktree(root, 'x')
}

const names = (book) => book.items.map((it) => it.heading ? `.${it.heading}` : `${'*'.repeat(it.depth)}${it.module}:${it.path}`)

test('the tree lists both books in nav order, then pages no nav lists', async (t) => {
  const wt = await topic(t)
  const [manual, docs] = await books.tree(wt)
  assert.equal(manual.title, 'Jam manual')
  assert.deepEqual(names(manual), [
    '*ROOT:index.adoc', '.Inbox', '*ROOT:inbox/channels.adoc', '**ROOT:inbox/threads.adoc', '*ROOT:inbox/boards.adoc',
    '.Projects', '*projects:agent-context.adoc',
    '.Not in nav', '*ROOT:orphan.adoc',
  ])
  assert.equal(manual.items[0].file, 'manual/modules/ROOT/pages/index.adoc')
  assert.deepEqual(manual.attachments, { ROOT: ['proto.html'] })
  assert.deepEqual(manual.modules, ['ROOT', 'projects'])
  assert.equal(docs.title, 'Architecture')
  assert.deepEqual(names(docs), ['*ROOT:INDEX.adoc', '**ROOT:manual.adoc', '**ROOT:changes.adoc'])
})

test('the tree labels each page with its nav text, else its title, else its file name', async (t) => {
  const { root } = fixture(t, { files: { ...FILES, 'manual/modules/ROOT/pages/untitled.adoc': 'No title here.\n' } })
  await topics.open(root, { topic: 'x', title: 'X' }, { log: () => {} })
  const [manual, docs] = await books.tree(topics.worktree(root, 'x'))
  const labels = (book) => book.items.filter((it) => !it.heading).map((it) => it.label)
  assert.deepEqual(labels(manual), ['About', 'Channels', 'Threads', 'Boards', 'Context', 'Orphan', 'untitled'])
  assert.deepEqual(labels(docs), ['Index', 'Manual', 'Changes'])
})

test('New page writes the header and lists the page after its directory in the nav', async (t) => {
  const wt = await topic(t)
  const out = await books.newPage(wt, { book: 'manual', module: 'ROOT', path: 'inbox/whiteboards.adoc', title: 'Whiteboards' })
  assert.equal(out.file, 'manual/modules/ROOT/pages/inbox/whiteboards.adoc')
  assert.equal(readFileSync(join(wt, out.file), 'utf8'), '= Whiteboards\n:page-area: ROOT\n:page-id: ROOT/inbox/whiteboards\n\n')
  assert.equal(readFileSync(join(wt, 'manual/modules/ROOT/nav.adoc'), 'utf8'),
    '* xref:index.adoc[About]\n\n.Inbox\n* xref:inbox/channels.adoc[Channels]\n** xref:inbox/threads.adoc[Threads]\n* xref:inbox/boards.adoc[Boards]\n* xref:inbox/whiteboards.adoc[]\n')
})

test('New page in the architecture book takes its metadata and the nav depth of its siblings', async (t) => {
  const wt = await topic(t)
  await books.newPage(wt, { book: 'docs', module: 'ROOT', path: 'manual-specboard.adoc', title: 'The spec whiteboard' }, { today: '2026-12-09' })
  assert.equal(readFileSync(join(wt, 'docs/modules/ROOT/pages/manual-specboard.adoc'), 'utf8'),
    '= The spec whiteboard\n:summary: \n:read_when: \n:owns: \n:prereqs: \n:tier: leaf\n:updated: 2026-12-09\n\n')
  assert.equal(readFileSync(join(wt, 'docs/modules/ROOT/nav.adoc'), 'utf8'),
    '* xref:INDEX.adoc[]\n** xref:manual.adoc[]\n** xref:changes.adoc[]\n** xref:manual-specboard.adoc[]\n')
  const [, docs] = await books.tree(wt)
  assert.ok(names(docs).includes('**ROOT:manual-specboard.adoc'))
})

test('New page in a new directory goes at the end of its module nav', async (t) => {
  const wt = await topic(t)
  await books.newPage(wt, { book: 'manual', module: 'projects', path: 'keys/rotate.adoc', title: 'Rotating keys' })
  assert.equal(readFileSync(join(wt, 'manual/modules/projects/nav.adoc'), 'utf8'),
    '.Projects\n* xref:agent-context.adoc[Context]\n* xref:keys/rotate.adoc[]\n')
})

test('New page refuses a page that exists, a bad path, or a missing module', async (t) => {
  const wt = await topic(t)
  await assert.rejects(books.newPage(wt, { book: 'manual', module: 'ROOT', path: 'index.adoc', title: 'T' }), /exists/)
  await assert.rejects(books.newPage(wt, { book: 'manual', module: 'ROOT', path: '../x.adoc', title: 'T' }), /page path/)
  await assert.rejects(books.newPage(wt, { book: 'manual', module: 'ROOT', path: 'x.md', title: 'T' }), /page path/)
  await assert.rejects(books.newPage(wt, { book: 'manual', module: 'nope', path: 'x.adoc', title: 'T' }), /no module/)
  await assert.rejects(books.newPage(wt, { book: 'web', module: 'ROOT', path: 'x.adoc', title: 'T' }), /no book/)
})

test('Remove deletes the page and its nav entry, moving its children up', async (t) => {
  const wt = await topic(t)
  await books.removePage(wt, 'manual/modules/ROOT/pages/inbox/channels.adoc')
  assert.equal(existsSync(join(wt, 'manual/modules/ROOT/pages/inbox/channels.adoc')), false)
  assert.equal(readFileSync(join(wt, 'manual/modules/ROOT/nav.adoc'), 'utf8'),
    '* xref:index.adoc[About]\n\n.Inbox\n* xref:inbox/threads.adoc[Threads]\n* xref:inbox/boards.adoc[Boards]\n')
  await books.removePage(wt, 'manual/modules/projects/pages/agent-context.adoc')
  assert.equal(readFileSync(join(wt, 'manual/modules/projects/nav.adoc'), 'utf8'), '.Projects\n')
})

test('Remove and page paths stay inside the books', async (t) => {
  const wt = await topic(t)
  await assert.rejects(books.removePage(wt, 'manual/modules/ROOT/pages/nope.adoc'), /does not exist/)
  await assert.rejects(books.removePage(wt, 'manual/modules/ROOT/attachments/proto.html'), /not a page/)
  assert.throws(() => books.pageFile(wt, 'manual/../README'), /not a book file/)
  assert.throws(() => books.pageFile(wt, '../../etc/passwd'), /not a book file/)
  assert.throws(() => books.pageFile(wt, 'web/app/x.adoc'), /not a book file/)
})
