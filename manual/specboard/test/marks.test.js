import assert from 'node:assert/strict'
import { readFileSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import { Catalog } from '../src/catalog.js'
import { compare, compareMarkdown, markdown } from '../src/compare.js'
import { openBlock, refenceMarkdown, remark, remarkMarkdown, removedMarks, removedMarksMarkdown, removedName } from '../src/marks.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'
import { MIXED, fixture, git } from './fixture.js'

const PAGE = 'docs/modules/ROOT/pages/manual.adoc'
const CHANGES = 'docs/modules/ROOT/pages/changes.adoc'
// The prototype's page (specboard-prototype.html on goal), cut down.
const GOAL = `= Whiteboards
:page-area: ROOT

A whiteboard is a shared drawing in one channel.

== Starting a board

In a channel you can post in,
click New whiteboard in the header.

Type a title and click Start.

== Working live with sessions

The board is live.

Changes to a board do not post a message.
`

async function topic (t) {
  const { root } = fixture(t)
  await topics.open(root, { topic: 'board', title: 'Board' }, { log: () => {} })
  const wt = topics.worktree(root, 'board')
  const catalog = await new Catalog(wt).load()
  t.after(() => catalog.close())
  return { root, wt, catalog }
}

// mark marks text as a change of the topic board to a page whose goal text
// is base, as the server does, and checks the result as the books' build
// does: changes.js with unmarked: error, every site this topic's.
function mark (catalog, text, { base = GOAL, file = PAGE } = {}) {
  const pages = [{ file, text, base }]
  const found = compare(catalog, { pages }).get(file)
  const out = remark(text, found, 'board', { isNew: base == null })
  // Back to goal: no site, and so no section on the Changes page.
  if (out === base) return out
  const ids = new Set([...out.matchAll(/change(?:=|::|: )([a-z0-9-]+)/g)].map((m) => m[1]))
  const changes = '= Changes\n' + [...ids].map((id) => `\n[#${id}]\n== ${id}\n\nIt changes.\n`).join('')
  let checked
  try {
    checked = compare(catalog, { pages: [{ file, text: out, base }, { file: CHANGES, text: changes, base: null }], unmarked: 'error' })
  } catch (err) {
    // Another change whose site this topic took is for Check to report.
    const left = err.message.split('\n').slice(1).filter((l) => !/: (?!board )[a-z0-9-]+ has no change site/.test(l))
    if (left.length) throw err
    return out
  }
  for (const anchor of checked.get(file).sites) assert.match(anchor, /^change-board-\d+$/)
  return out
}

test('an edited block gets the topic\'s mark, and loses it when it goes back', async (t) => {
  const { catalog } = await topic(t)
  const edited = GOAL.replace('The board is live.', 'The board is live for everyone.')
  const marked = mark(catalog, edited)
  assert.equal(marked, edited.replace('The board is live for', '[change=board]\nThe board is live for'))
  // Marking again changes nothing.
  assert.equal(mark(catalog, marked), marked)
  // Back to its goal text: the mark goes.
  assert.equal(mark(catalog, marked.replace(' for everyone', '')), GOAL)
})

test('a new section all of whose blocks are new gets one mark, on its heading', async (t) => {
  const { catalog } = await topic(t)
  const added = GOAL + '\n== Images on a board\n\nPaste or drop an image.\n\n* One\n* Two\n'
  assert.equal(mark(catalog, added), GOAL + '\n[change=board]\n== Images on a board\n\nPaste or drop an image.\n\n* One\n* Two\n')
  // Its blocks' own marks, the topic's or another change's, go.
  const typed = GOAL + '\n== Images on a board\n\n[change=board]\nPaste or drop an image.\n\n[change=other]\n* One\n* Two\n'
  assert.equal(mark(catalog, typed), GOAL + '\n[change=board]\n== Images on a board\n\nPaste or drop an image.\n\n* One\n* Two\n')
})

test('a section with some new blocks marks those blocks', async (t) => {
  const { catalog } = await topic(t)
  const edited = GOAL.replace('Type a title and click Start.', 'Type a title and click Start.\n\n.Note\n[#tip]\nThe title can change later.')
  assert.equal(mark(catalog, edited), GOAL.replace('Type a title and click Start.', 'Type a title and click Start.\n\n.Note\n[#tip]\n[change=board]\nThe title can change later.'))
})

test('removed text with nothing in its place gets change::<topic>[], which goes when the text comes back', async (t) => {
  const { catalog } = await topic(t)
  const removed = GOAL.replace('Type a title and click Start.\n\n', '')
  const marked = mark(catalog, removed)
  assert.equal(marked, GOAL.replace('Type a title and click Start.\n\n', 'change::board[]\n\n'))
  assert.equal(mark(catalog, marked), marked)
  assert.equal(mark(catalog, marked.replace('change::board[]\n\n', 'Type a title and click Start.\n\n')), GOAL)
  // At the end of the page.
  const end = GOAL.replace('\nChanges to a board do not post a message.\n', '')
  assert.equal(mark(catalog, end), end + '\nchange::board[]\n')
  // Removed in one place and edited in another: each has its mark.
  assert.equal(mark(catalog, removed.replace('The board is live.', 'The board is live now.')), marked.replace('The board is live.', '[change=board]\nThe board is live now.'))
  // Removed and replaced in place: the new text carries the change, no macro.
  const replaced = removed.replace('click New whiteboard in the header.', 'click New whiteboard.')
  assert.equal(mark(catalog, replaced), replaced.replace('In a channel', '[change=board]\nIn a channel'))
})

test('a block marked by another change that this topic edits takes this topic\'s mark', async (t) => {
  const { catalog } = await topic(t)
  const base = GOAL.replace('The board is live.', '[#live,change=cov-1]\nThe board is live.')
  const edited = base.replace('The board is live.', 'The board is very live.')
  assert.equal(mark(catalog, edited, { base }), edited.replace('change=cov-1', 'change=board'))
  // One the topic does not edit keeps its mark.
  const other = base.replace('In a channel', 'In any channel')
  assert.equal(mark(catalog, other, { base }), other.replace('In any channel', '[change=board]\nIn any channel'))
  // Text removed where another change marked a removal: this topic's mark
  // goes first, so the removed text is this topic's.
  const before = GOAL.replace('Type a title', 'change::cov-1[]\n\nType a title')
  const gone = before.replace('Type a title and click Start.\n\n', '')
  assert.equal(mark(catalog, gone, { base: before }), gone.replace('change::cov-1[]', 'change::board[]\n\nchange::cov-1[]'))
})

test('a mark typed by hand on a changed block is kept when it names this topic, and replaced when not', async (t) => {
  const { catalog } = await topic(t)
  const typed = GOAL.replace('The board is live.', '[change=board]\nThe board is live, really.')
  assert.equal(mark(catalog, typed), typed)
  assert.equal(mark(catalog, typed.replace('change=board', 'change=bogus')), typed)
  // On a block the topic did not change, only a mark naming the topic goes.
  const unchanged = GOAL.replace('The board is live.', '[change=board]\nThe board is live.')
  assert.equal(mark(catalog, unchanged), GOAL)
})

test('a new page gets :page-change:, and so does a page whose title changed', async (t) => {
  const { catalog } = await topic(t)
  const added = '= Board images\n:page-area: ROOT\n\nSizes.\n\n[change=board]\nMore.\n'
  assert.equal(mark(catalog, added, { base: null }), '= Board images\n:page-change: board\n:page-area: ROOT\n\nSizes.\n\nMore.\n')
  const retitled = GOAL.replace('= Whiteboards', '= Boards')
  assert.equal(mark(catalog, retitled), retitled.replace('= Boards\n', '= Boards\n:page-change: board\n'))
  assert.equal(mark(catalog, mark(catalog, retitled).replace('= Boards', '= Whiteboards')), GOAL)
  // A page another change marked takes this topic's mark when its title changes.
  const base = GOAL.replace('= Whiteboards\n', '= Whiteboards\n:page-change: cov-1\n')
  const other = base.replace('= Whiteboards', '= Boards')
  assert.equal(mark(catalog, other, { base }), other.replace('cov-1', 'board'))
})

test('a removed page is listed on its book\'s Changes page, in the topic\'s section', () => {
  const page = '= Changes\n\n[#older]\n== Older\n\nIt changed.\n\n[#board]\n== Board\n\nWhat it does.\n\n[#later]\n== Later\n\nX.\n'
  const listed = removedMarks(page, 'board', [removedName('docs/modules/ROOT/pages/inbox/old.adoc'), removedName('docs/modules/ops/pages/x.adoc')])
  assert.equal(listed, page.replace('What it does.\n', 'What it does.\n\nchange::board[removed=inbox/old.adoc]\nchange::board[removed=ops:x.adoc]\n'))
  assert.equal(removedMarks(listed, 'board', ['inbox/old.adoc']), page.replace('What it does.\n', 'What it does.\n\nchange::board[removed=inbox/old.adoc]\n'))
  assert.equal(removedMarks(listed, 'board', []), page)
})

// until polls fn until it returns true.
async function until (fn, ms = 5000) {
  for (const end = Date.now() + ms; Date.now() < end; await new Promise((resolve) => setTimeout(resolve, 20))) {
    if (await fn()) return
  }
  assert.fail('timed out')
}

test('the server marks an open page in its Yjs document, and a page on disk, and lists the topic\'s changes', async (t) => {
  const { root, seed, origin } = fixture(t)
  // A page with text on goal.
  writeFileSync(join(seed, PAGE), GOAL)
  git(seed, 'commit', '--quiet', '-am', 'page')
  git(seed, 'push', '--quiet', origin, 'goal')
  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => '', options: { marks: { delay: 20 }, cosync: { delay: 20 } } })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body) => (await fetch(base + path, { method, headers: { 'content-type': 'application/json' }, body: body && JSON.stringify(body) })).json()
  await call('POST', '/api/topics', { topic: 'board', title: 'Board' })
  const wt = topics.worktree(root, 'board')

  // An open page: an edit, marked in the document a moment later.
  const page = await app.cosync.open('board', await app.page('board', PAGE))
  page.text.insert(page.text.toString().indexOf('live.'), 'very ')
  await until(() => page.text.toString().includes('[change=board]\nThe board is very live.'))
  await until(() => readFileSync(join(wt, PAGE), 'utf8').includes('[change=board]'))

  // A page nobody has open, edited on disk and then a new page and a
  // removed one.
  const index = 'docs/modules/ROOT/pages/INDEX.adoc'
  writeFileSync(join(wt, index), '= Index\n\nNew text.\n')
  const added = await call('POST', '/api/topics/board/pages', { book: 'docs', module: 'ROOT', path: 'fresh.adoc', title: 'Fresh' })
  await call('DELETE', `/api/topics/board/page?file=${encodeURIComponent('docs/modules/ROOT/pages/manual.adoc')}`)
  await until(() => readFileSync(join(wt, index), 'utf8') === '= Index\n\n[change=board]\nNew text.\n')
  await until(() => /^:page-change: board$/m.test(readFileSync(join(wt, added.file), 'utf8')))
  await until(() => readFileSync(join(wt, CHANGES), 'utf8').includes('change::board[removed=manual.adoc]'))

  const changes = await call('GET', '/api/topics/board/changes')
  assert.deepEqual(changes.pages, { [CHANGES]: 'changed', [index]: 'changed', [added.file]: 'new' })
  assert.deepEqual(changes.removed, [PAGE])
  assert.deepEqual(changes.sites.map((s) => [s.file, s.anchor]), [[index, 'change-board-1'], [added.file, 'change-board-1']])
  const tree = (await call('GET', '/api/topics/board/tree')).books.find((b) => b.book === 'docs').items
  assert.equal(tree.find((it) => it.file === added.file).flag, 'new')
  assert.equal(tree.find((it) => it.file === index).flag, 'changed')
  assert.deepEqual(tree.slice(-2), [{ heading: 'Removed' }, { module: 'ROOT', path: 'manual.adoc', file: PAGE, label: '', depth: 1, flag: 'removed', removed: true }])

  // The preview shows the change site, as changes.js does.
  const out = await call('POST', '/api/topics/board/render', { file: index, text: '= Index\n\n[change=board]\nNew text.\n' })
  assert.match(out.html, /<div class="change-site" id="change-board-1"><div class="change-nav"><a class="change-name" href="changes.html#board">Board<\/a><span class="change-count">1 of 2<\/span><span class="change-prev"><\/span><a class="change-next" href="fresh.html#change-board-1">Next ›<\/a>/)
  assert.match(out.html, /class="paragraph specboard-line-4 change-new"/)
  // An unchanged page renders as before.
  const plain = await call('POST', '/api/topics/board/render', { file: 'manual/modules/ROOT/pages/index.adoc', text: '= About\n' })
  assert.doesNotMatch(plain.html, /change-site/)
  // With no goal to compare with, a page still renders, without its sites.
  git(root, 'update-ref', '-d', 'refs/remotes/origin/goal')
  const bare = await call('POST', '/api/topics/board/render', { file: index, text: '= Index\n\nNew text.\n' })
  assert.match(bare.html, /New text\./)
  assert.doesNotMatch(bare.html, /change-site/)
})

test('a page the catalog lacks yet is left for the next pass', async (t) => {
  const { catalog } = await topic(t)
  // A new page not yet in the catalog is skipped, not an error.
  const file = 'docs/modules/ROOT/pages/later.adoc'
  const out = compare(catalog, { pages: [{ file, text: '= Later\n', base: null }] })
  assert.equal(out.size, 0)
})

test('a topic reopened from a branch whose marks name another change keeps them', async (t) => {
  const { root, seed, origin } = fixture(t)
  writeFileSync(join(seed, PAGE), GOAL)
  git(seed, 'commit', '--quiet', '-am', 'page')
  git(seed, 'push', '--quiet', origin, 'goal')
  // The branch of COV-123, marked by hand: an edited block, a new page and
  // its Changes section.
  const fresh = 'docs/modules/ROOT/pages/fresh.adoc'
  const marked = GOAL.replace('The board is live.', '[change=COV-123]\nThe board is very live.')
  git(seed, 'checkout', '--quiet', '-b', 'manual/goal-foo')
  writeFileSync(join(seed, PAGE), marked)
  writeFileSync(join(seed, fresh), '= Fresh\n:page-change: COV-123\n\nNew.\n')
  writeFileSync(join(seed, CHANGES), readFileSync(join(seed, CHANGES), 'utf8') + '\n[#COV-123]\n== Short ids\n\nShorter.\n')
  git(seed, 'add', '-A')
  git(seed, 'commit', '--quiet', '-m', 'COV-123')
  git(seed, 'push', '--quiet', origin, 'manual/goal-foo')

  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => '', options: { marks: { delay: 20 }, cosync: { delay: 20 } } })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body) => (await fetch(base + path, { method, headers: { 'content-type': 'application/json' }, body: body && JSON.stringify(body) })).json()
  const out = await call('POST', '/api/topics', { topic: 'foo', title: 'Foo' })
  assert.equal(out.reopened, true)
  assert.equal(out.change, 'COV-123')
  const wt = topics.worktree(root, 'foo')

  // An edit on disk takes the topic's change id, and a pass leaves the others.
  const index = 'docs/modules/ROOT/pages/INDEX.adoc'
  writeFileSync(join(wt, index), '= Index\n\nNew text.\n')
  await call('GET', '/api/topics/foo/changes')
  await until(() => readFileSync(join(wt, index), 'utf8') === '= Index\n\n[change=COV-123]\nNew text.\n')
  const changes = await call('GET', '/api/topics/foo/changes')
  assert.deepEqual(changes.sites.map((s) => [s.file, s.anchor]), [[index, 'change-COV-123-1'], [PAGE, 'change-COV-123-1'], [fresh, 'change-COV-123-1']])
  assert.equal(readFileSync(join(wt, PAGE), 'utf8'), marked)
  assert.equal(readFileSync(join(wt, fresh), 'utf8'), '= Fresh\n:page-change: COV-123\n\nNew.\n')
  assert.doesNotMatch(readFileSync(join(wt, CHANGES), 'utf8'), /foo/)
})

// --- Markdown books

const MD_PAGE = 'docs/manual.md'
const MD_CHANGES = 'docs/changes.md'
const MD_GOAL = `---
summary: The manual.
---
# Whiteboards

A whiteboard is a shared drawing in one channel.

## Starting a board

In a channel you can post in,
click New whiteboard in the header.

Type a title and click Start.

## Working live with sessions

The board is live.

Changes to a board do not post a message.
`

async function mdTopic (t) {
  const { root } = fixture(t, { files: { ...MIXED, [MD_PAGE]: MD_GOAL } })
  await topics.open(root, { topic: 'board', title: 'Board', change: 'COV-9' }, { log: () => {} })
  const wt = topics.worktree(root, 'board')
  const catalog = await new Catalog(wt, await topics.configOf(root, 'board')).load()
  t.after(() => catalog.close())
  return { root, wt, catalog, mod: await markdown() }
}

// mdMark marks text as a change COV-9 to a Markdown page whose goal text is
// base, as the server does, and checks the result as the book build does:
// its comparison with unmarked: error, every site COV-9's but where another
// change's section lost its sites.
function mdMark ({ catalog, mod }, text, { base = MD_GOAL, file = MD_PAGE } = {}) {
  // A page with a code block or container still open stays as it is.
  const fenced = refenceMarkdown(text)
  if (fenced == null) return text
  text = fenced
  const { found } = compareMarkdown(catalog, { pages: [{ file, text, base }], mod })
  const out = remarkMarkdown(text, found.get(file), 'COV-9')
  if (out === base) return out
  const ids = new Set([...out.matchAll(/(?:id=|change: )(COV-\d+)/g)].map((m) => m[1]))
  const changes = '---\n---\n# Changes\n' + [...ids].map((id) => `\n## ${id}: It\n\nIt changes.\n`).join('')
  const { books } = compareMarkdown(catalog, { pages: [{ file, text: out, base }, { file: MD_CHANGES, text: changes, base: null }], mod, unmarked: 'error' })
  const book = books.get('docs')
  const page = book.pages.get(file.slice('docs/'.length))
  assert.deepEqual([...(page?.messages ?? []), ...book.messages.filter((m) => !/^COV-(?!9\b)\d+ has no change site/.test(m.message))], [])
  for (const s of page?.sites ?? []) assert.match(s.anchor, /^change-cov-9-\d+$/)
  return out
}

test('Markdown: a run of changed blocks goes in one container, which goes when they go back', async (t) => {
  const c = await mdTopic(t)
  const edited = MD_GOAL.replace('The board is live.', 'The board is live for everyone.')
  const marked = mdMark(c, edited)
  assert.equal(marked, edited.replace('The board is live for everyone.\n', ':::change{id=COV-9}\n\nThe board is live for everyone.\n\n:::\n'))
  assert.equal(mdMark(c, marked), marked)
  assert.equal(mdMark(c, marked.replace(' for everyone', '')), MD_GOAL)
  // Two blocks in a row, one container; a new section, one container with
  // its heading.
  const two = MD_GOAL.replace('The board is live.\n\nChanges to a board', 'The board is live now.\n\nEdits to a board')
  assert.equal(mdMark(c, two), two.replace('The board is live now.', ':::change{id=COV-9}\n\nThe board is live now.').replace('a message.\n', 'a message.\n\n:::\n'))
  const added = MD_GOAL + '\n## Images\n\nPaste an image.\n\n- One\n- Two\n'
  assert.equal(mdMark(c, added), MD_GOAL + '\n:::change{id=COV-9}\n\n## Images\n\nPaste an image.\n\n- One\n- Two\n\n:::\n')
})

test('Markdown: removed text gets a ::change line, which goes when the text comes back', async (t) => {
  const c = await mdTopic(t)
  const removed = MD_GOAL.replace('Type a title and click Start.\n\n', '')
  const marked = mdMark(c, removed)
  assert.equal(marked, MD_GOAL.replace('Type a title and click Start.\n\n', '::change{id=COV-9}\n\n'))
  assert.equal(mdMark(c, marked), marked)
  assert.equal(mdMark(c, marked.replace('::change{id=COV-9}\n\n', 'Type a title and click Start.\n\n')), MD_GOAL)
  // At the end of the page.
  const end = MD_GOAL.replace('\nChanges to a board do not post a message.\n', '')
  assert.equal(mdMark(c, end), end + '\n::change{id=COV-9}\n')
  // Removed and replaced in place: the new text carries the change.
  const replaced = removed.replace('click New whiteboard in the header.', 'click New whiteboard.')
  assert.equal(mdMark(c, replaced), replaced.replace('In a channel you can post in,\nclick New whiteboard.\n', ':::change{id=COV-9}\n\nIn a channel you can post in,\nclick New whiteboard.\n\n:::\n'))
})

test('Markdown: a new page and a changed title get change: in the front matter', async (t) => {
  const c = await mdTopic(t)
  const fresh = '---\nsummary: New.\n---\n# Board images\n\nSizes.\n\n:::change{id=COV-1}\n\nMore.\n\n:::\n'
  assert.equal(mdMark(c, fresh, { base: null, file: 'docs/fresh.md' }), '---\nsummary: New.\nchange: COV-9\n---\n# Board images\n\nSizes.\n\nMore.\n')
  const retitled = MD_GOAL.replace('# Whiteboards', '# Boards')
  const marked = mdMark(c, retitled)
  assert.equal(marked, retitled.replace('summary: The manual.\n', 'summary: The manual.\nchange: COV-9\n'))
  assert.equal(mdMark(c, marked.replace('# Boards', '# Whiteboards')), MD_GOAL)
  // Another change's change: becomes this topic's when the title changes.
  const base = MD_GOAL.replace('summary: The manual.\n', 'summary: The manual.\nchange: COV-1\n')
  assert.equal(mdMark(c, base.replace('# Whiteboards', '# Boards'), { base }), base.replace('# Whiteboards', '# Boards').replace('COV-1', 'COV-9'))
})

test('Markdown: another change\'s mark on an edited block becomes this topic\'s; on the others it stays', async (t) => {
  const c = await mdTopic(t)
  const base = MD_GOAL.replace('The board is live.\n\nChanges to a board do not post a message.\n', ':::change{id=COV-1}\n\nThe board is live.\n\nChanges to a board do not post a message.\n\n:::\n')
  // The container splits: the edited block is this topic's.
  const edited = base.replace('The board is live.', 'The board is very live.')
  assert.equal(mdMark(c, edited, { base }), edited.replace('The board is very live.\n\n', 'The board is very live.\n\n:::\n\n:::change{id=COV-1}\n\n').replace(':::change{id=COV-1}\n\nThe board', ':::change{id=COV-9}\n\nThe board'))
  // A block the topic does not edit keeps its mark.
  const other = base.replace('In a channel', 'In any channel')
  assert.equal(mdMark(c, other, { base }), other.replace('In any channel you can post in,\nclick New whiteboard in the header.\n', ':::change{id=COV-9}\n\nIn any channel you can post in,\nclick New whiteboard in the header.\n\n:::\n'))
  // Text removed at another change's ::change line: this topic's goes first.
  const at = MD_GOAL.replace('Type a title', '::change{id=COV-1}\n\nType a title')
  const gone = at.replace('Type a title and click Start.\n\n', '')
  assert.equal(mdMark(c, gone, { base: at }), gone.replace('::change{id=COV-1}', '::change{id=COV-9}\n\n::change{id=COV-1}'))
})

test('Markdown: a mark typed by hand is kept when it names this topic, and replaced when not', async (t) => {
  const c = await mdTopic(t)
  const fenced = MD_GOAL.replace('The board is live.', ':::change{id=COV-9}\n\nThe board is live, really.\n\n:::')
  assert.equal(mdMark(c, fenced), fenced)
  assert.equal(mdMark(c, fenced.replace('id=COV-9', 'id=COV-77')), fenced)
  // On a block the topic did not change, only a mark naming the topic goes.
  const unchanged = MD_GOAL.replace('The board is live.', ':::change{id=COV-9}\n\nThe board is live.\n\n:::')
  assert.equal(mdMark(c, unchanged), MD_GOAL)
})


test('Markdown: a change fence is longer than any colon fence in the blocks it holds', async (t) => {
  const c = await mdTopic(t)
  // An edited note: ::::change around :::note.
  const base = MD_GOAL.replace('The board is live.\n', ':::note\nA note.\n:::\n')
  const note = base.replace('A note.', 'A longer note.')
  const marked = mdMark(c, note, { base })
  assert.equal(marked, note.replace(':::note\n', '::::change{id=COV-9}\n\n:::note\n').replace('note.\n:::\n', 'note.\n:::\n\n::::\n'))
  assert.equal(mdMark(c, marked, { base }), marked)
  assert.equal(mdMark(c, marked.replace('A longer note.', 'A note.'), { base }), base)
  // A nested ::::internal.
  const nbase = MD_GOAL.replace('The board is live.\n', '::::internal\n:::note\nA note.\n:::\n::::\n')
  const nested = nbase.replace('A note.', 'A longer note.')
  const nmarked = mdMark(c, nested, { base: nbase })
  assert.equal(nmarked, nested.replace('::::internal\n', ':::::change{id=COV-9}\n\n::::internal\n').replace(':::\n::::\n', ':::\n::::\n\n:::::\n'))
  assert.equal(mdMark(c, nmarked, { base: nbase }), nmarked)
  // A new code block with a ::: line in it keeps that line.
  const code = MD_GOAL + '\n```md\n:::\n```\n'
  const cmarked = mdMark(c, code)
  assert.equal(cmarked, MD_GOAL + '\n::::change{id=COV-9}\n\n```md\n:::\n```\n\n::::\n')
  assert.equal(mdMark(c, cmarked), cmarked)
  assert.equal(mdMark(c, cmarked.replace('::::change{id=COV-9}\n\n```md\n:::\n```\n\n::::\n', '```md\n::: and more\n```\n')), MD_GOAL + '\n::::change{id=COV-9}\n\n```md\n::: and more\n```\n\n::::\n')
})


test('Markdown: a note or a code block typed inside a 3-colon change leaves no stray fence', async (t) => {
  const c = await mdTopic(t)
  const marked = mdMark(c, MD_GOAL.replace('The board is live.', 'The board is live now.'))
  const note = marked.replace('The board is live now.\n', 'The board is live now.\n\n:::note\nHi\n:::\n')
  const nmarked = mdMark(c, note)
  assert.equal(nmarked, note.replace(':::change', '::::change').replace(':::\n\n:::\n', ':::\n\n::::\n'))
  assert.equal(mdMark(c, nmarked), nmarked)
  const code = marked.replace('The board is live now.\n', 'The board is live now.\n\n```md\n:::\n```\n')
  const cmarked = mdMark(c, code)
  assert.equal(cmarked, code.replace(':::change', '::::change').replace('```\n\n:::\n', '```\n\n::::\n'))
  assert.equal(mdMark(c, cmarked), cmarked)
  // Typed over several passes, the same.
  const typed = (steps) => steps.reduce((text, [at, add]) => mdMark(c, text.replace(at, at + add)), marked)
  assert.equal(typed([['now.\n', '\n:::note\n'], [':::note\n', 'Hi\n:::\n']]), nmarked)
  assert.equal(typed([['now.\n', '\n```md\n'], ['```md\n', ':::\n'], [':::\n', '```\n']]), cmarked)
  assert.equal(typed([['now.\n', '\n```js\n'], ['```js\n', 'let a = 1\n'], ['= 1\n', '```\n']]), marked.replace('now.\n', 'now.\n\n```js\nlet a = 1\n```\n'))
  // A longer fence typed inside: the change's 3-colon close does not close
  // the inner container for the author.
  const outer = marked.replace(':::change', ':::::change').replace('now.\n\n:::\n', 'now.\n\n::::outer\nHi\n::::\n\n:::::\n')
  assert.equal(typed([['now.\n', '\n::::outer\n'], ['::::outer\n', 'Hi\n::::\n']]), outer)
  assert.equal(typed([['now.\n', '\n:::::tip\n'], [':::::tip\n', 'Hi\n:::::\n']]), outer.replace(':::::change', '::::::change').replace('::::outer\nHi\n::::\n\n:::::\n', ':::::tip\nHi\n:::::\n\n::::::\n'))
  assert.deepEqual(openBlock(marked.replace('now.\n', 'now.\n\n::::outer\n')), { line: 21, what: 'container' })
  // A note right under a paragraph, a list item or a quote, in one go or
  // two passes.
  const under = (lead) => {
    const start = mdMark(c, marked.replace('The board is live now.\n', lead))
    const want = start.replace(':::change', '::::change').replace(lead + '\n:::\n', lead + ':::note\nHi\n:::\n\n::::\n')
    assert.equal(mdMark(c, start.replace(lead, lead + ':::note\nHi\n:::\n')), want)
    assert.equal([[lead, ':::note\n'], [':::note\n', 'Hi\n:::\n']].reduce((text, [at, add]) => mdMark(c, text.replace(at, at + add)), start), want)
  }
  under('The board is live now.\n')
  under('- The board is live now.\n')
  under('> The board is live now.\n')
  // A :::word line with text after the name is a paragraph's.
  for (const text of ['now.\n\n:::foo blocks.\n', 'now, as in\n:::foo blocks.\n:::bar too.\n']) {
    const inPara = marked.replace('now.\n', text)
    assert.equal(openBlock(inPara), null)
    assert.equal(mdMark(c, inPara), inPara)
  }
  // While a code block or container is open, the page is not marked.
  assert.equal(refenceMarkdown(marked.replace('now.\n', 'now.\n\n:::note\n')), null)
  assert.equal(refenceMarkdown(marked.replace('now.\n', 'now.\n\n```js\n')), null)
  // A fence that is long enough already, and a code block's colons, stay.
  assert.equal(refenceMarkdown(nmarked), nmarked)
  assert.equal(refenceMarkdown('```\n:::change{id=A-1}\n:::note\n:::\n:::\n```\n'), '```\n:::change{id=A-1}\n:::note\n:::\n:::\n```\n')
  // Nested changes in one go; ```js``` is a line of text, not a fence.
  assert.equal(refenceMarkdown('::::change{id=A-1}\n\n:::change{id=B-2}\n\n:::note\nhi\n:::\n\n:::\n\n::::\n'), ':::::change{id=A-1}\n\n::::change{id=B-2}\n\n:::note\nhi\n:::\n\n::::\n\n:::::\n')
  assert.equal(refenceMarkdown(':::change{id=A-1}\n\n```js```\n\n:::note\nhi\n:::\n\n:::\n'), '::::change{id=A-1}\n\n```js```\n\n:::note\nhi\n:::\n\n::::\n')
})

test('Markdown: a container opens as micromark-extension-directive reads its fence: a label with brackets, a quoted }, any name', () => {
  const inChange = (opener) => `:::change{id=A-1}\n\n${opener}\nHi\n:::\n\n:::\n`
  for (const opener of [':::tip[See [the ADR](x.md)]', ':::tip[a \\] b]', ':::note{title="a}b"}', ":::note{title='a}b' .x #y k=v}", ':::2col', ':::écrit']) {
    assert.equal(refenceMarkdown(inChange(opener)), inChange(opener).replace(':::change', '::::change').replace(':::\n\n:::\n', ':::\n\n::::\n'), opener)
  }
  // Not an opener: a paragraph's text, which the change's fence closes after.
  for (const text of [':::tip[unclosed', ':::note{title="a}', ':::-x', ':::tip-', ':::tip[a]x', ':::note{a=<b}']) {
    assert.equal(refenceMarkdown(inChange(text)), inChange(text), text)
  }
})

test('Markdown: a container\'s closing fence in a code block in it ends the code block too, as micromark has it', () => {
  // The outer container closes in the code block, so the second code block is
  // open at the end: the board leaves the page as it is.
  const text = ':::change{id=A-1}\n\n::::outer\n```\n::::\n```\n::::\n\n:::\n'
  assert.equal(refenceMarkdown(text), null)
  assert.deepEqual(openBlock(text), { line: 6, what: 'code block' })
  // A change's own fence in a code block is the code's: the board refences it.
  assert.equal(refenceMarkdown(':::change{id=A-1}\n\n```\n:::\n```\n\n:::\n'), '::::change{id=A-1}\n\n```\n:::\n```\n\n::::\n')
})

test('Markdown: a CRLF page gets marks with CRLF line ends and one blank line around them', async (t) => {
  const c = await mdTopic(t)
  const base = MD_GOAL.replace(/\n/g, '\r\n')
  const edited = base.replace('The board is live.', 'The board is live for everyone.')
  const marked = mdMark(c, edited, { base })
  assert.equal(marked, edited.replace('The board is live for everyone.\r\n', ':::change{id=COV-9}\r\n\r\nThe board is live for everyone.\r\n\r\n:::\r\n'))
  assert.equal(mdMark(c, marked, { base }), marked)
})
test('Markdown: a removed page is listed on its book\'s changes.md, in the topic\'s section', () => {
  const page = '---\n---\n# Changes\n\n## COV-1: Older\n\nIt changed.\n\n## COV-9: Board\n\nWhat it does.\n\n## COV-12: Later\n\nX.\n'
  const listed = removedMarksMarkdown(page, 'COV-9', ['usage/old.md', 'gone.md'])
  assert.equal(listed, page.replace('What it does.\n', 'What it does.\n\n::change{id=COV-9 removed=gone.md}\n::change{id=COV-9 removed=usage/old.md}\n'))
  assert.equal(removedMarksMarkdown(listed, 'COV-9', ['gone.md']), page.replace('What it does.\n', 'What it does.\n\n::change{id=COV-9 removed=gone.md}\n'))
  assert.equal(removedMarksMarkdown(listed, 'COV-9', []), page)
  // No section: at the end of the page.
  assert.equal(removedMarksMarkdown('# Changes\n', 'COV-9', ['a.md']), '# Changes\n\n::change{id=COV-9 removed=a.md}\n')
})

test('Markdown: the server marks an open page and a page on disk, lists the changes, and the preview shows the sites', async (t) => {
  const { root } = fixture(t, { files: { ...MIXED, [MD_PAGE]: MD_GOAL } })
  const app = await createApp({ root, to: 'user:x', log: () => {}, bundle: async () => '', options: { marks: { delay: 20 }, cosync: { delay: 20 } } })
  const server = await app.listen(0)
  t.after(() => server.close())
  const base = `http://127.0.0.1:${server.address().port}`
  const call = async (method, path, body) => (await fetch(base + path, { method, headers: { 'content-type': 'application/json' }, body: body && JSON.stringify(body) })).json()
  await call('POST', '/api/topics', { topic: 'board', title: 'Board', change: 'COV-9' })
  const wt = topics.worktree(root, 'board')

  const page = await app.cosync.open('board', await app.page('board', MD_PAGE))
  page.text.insert(page.text.toString().indexOf('live.'), 'very ')
  await until(() => page.text.toString().includes(':::change{id=COV-9}\n\nThe board is very live.\n\n:::\n'))
  await until(() => readFileSync(join(wt, MD_PAGE), 'utf8').includes(':::change{id=COV-9}'))

  // A page nobody has open, edited on disk, and a removed page.
  const serve = 'docs/usage/serve.md'
  writeFileSync(join(wt, serve), '---\n---\n# Serve `jam`\n\nNew text.\n')
  await call('DELETE', `/api/topics/board/page?file=${encodeURIComponent('docs/decisions/0001.md')}`)
  await until(() => readFileSync(join(wt, serve), 'utf8') === '---\n---\n# Serve `jam`\n\n:::change{id=COV-9}\n\nNew text.\n\n:::\n')
  await until(() => readFileSync(join(wt, MD_CHANGES), 'utf8').includes('::change{id=COV-9 removed=decisions/0001.md}'))

  const changes = await call('GET', '/api/topics/board/changes')
  assert.deepEqual(changes.pages, { [MD_CHANGES]: 'changed', [MD_PAGE]: 'changed', [serve]: 'changed' })
  assert.deepEqual(changes.removed, ['docs/decisions/0001.md'])
  assert.deepEqual(changes.sites.map((s) => [s.file, s.anchor, s.change, s.n]), [[MD_PAGE, 'change-cov-9-1', 'COV-9', 1], [serve, 'change-cov-9-1', 'COV-9', 2]])

  // The preview: the change site, as the book build draws it.
  const out = await call('POST', '/api/topics/board/render', { file: serve, text: readFileSync(join(wt, serve), 'utf8') })
  assert.match(out.html, /<div class="change-site" id="change-cov-9-1"><div class="change-nav"><a class="change-name" href="\.\.\/changes\.html#cov-9-board">COV-9: Board<\/a><span class="change-count">2 of 2<\/span>/)
  // Not marked yet: the change Not marked.
  const typing = await call('POST', '/api/topics/board/render', { file: 'docs/INDEX.md', text: readFileSync(join(wt, 'docs/INDEX.md'), 'utf8') + '\nMore.\n' })
  assert.match(typing.html, /class="change-name" href="changes\.html#not-marked">Not marked</)
  const plain = await call('POST', '/api/topics/board/render', { file: 'docs/INDEX.md', text: readFileSync(join(wt, 'docs/INDEX.md'), 'utf8') })
  assert.doesNotMatch(plain.html, /change-site/)
})
