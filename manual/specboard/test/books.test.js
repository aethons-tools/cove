import assert from 'node:assert/strict'
import { existsSync, readFileSync, utimesSync, writeFileSync } from 'node:fs'
import { join } from 'node:path'
import { test } from 'node:test'
import * as books from '../src/books.js'
import { Catalog } from '../src/catalog.js'
import { DEFAULTS } from '../src/config.js'
import { bookbuild } from '../src/render.js'
import * as topics from '../src/topics.js'
import { FILES, MIXED, fixture } from './fixture.js'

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

test('a tree label is plain text, and a title comes from the page\'s header only', async (t) => {
  const { root } = fixture(t, {
    files: {
      ...FILES,
      'manual/modules/ROOT/nav.adoc': FILES['manual/modules/ROOT/nav.adoc'] + '* xref:specs.adoc[Destination header specs (`+identity_in+` / `apply`)]\n',
      'manual/modules/ROOT/pages/specs.adoc': '= Specs\n',
      'manual/modules/ROOT/pages/coded.adoc': '// A comment\n:page-id: coded\n= The `+x+` and ++y++ page\n',
      'manual/modules/ROOT/pages/untitled.adoc': 'No title here.\n\n----\n= Not a title\n----\n',
    },
  })
  await topics.open(root, { topic: 'x', title: 'X' }, { log: () => {} })
  const [manual] = await books.tree(topics.worktree(root, 'x'))
  const label = (path) => manual.items.find((it) => it.path === path).label
  assert.equal(label('specs.adoc'), 'Destination header specs (identity_in / apply)')
  assert.equal(label('coded.adoc'), 'The x and y page')
  assert.equal(label('untitled.adoc'), 'untitled')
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

async function mixed (t) {
  const { root } = fixture(t, { files: MIXED })
  await topics.open(root, { topic: 'x', title: 'X' }, { log: () => {} })
  return topics.worktree(root, 'x')
}

const mdNames = (book) => book.items.map((it) => it.heading ? `.${it.heading}` : `${'*'.repeat(it.depth)}${it.path}`)

test('a Markdown book\'s tree: its Changes page, its nav.md files in order and depth, then pages no nav lists', async (t) => {
  const wt = await mixed(t)
  const [manual, docs] = await books.tree(wt)
  assert.equal(manual.kind, 'asciidoc')
  assert.equal(docs.kind, 'markdown')
  assert.equal(docs.title, 'Architecture')
  assert.deepEqual(docs.areas, ['', 'usage'])
  assert.deepEqual(mdNames(docs), [
    '*changes.md', '*INDEX.md', '**manual.md', '***manual-diagrams.md', '.Decisions', '*decisions/0001.md',
    '.Usage', '*usage/serve.md',
    '.Not in nav', '*orphan.md',
  ])
  // Labels: the nav entry's text, else the page's title, else its file name.
  assert.deepEqual(docs.items.filter((it) => !it.heading).map((it) => it.label),
    ['Changes', 'Index', 'The manual', 'Diagrams', 'ADR 1', 'Serving', 'orphan'])
  assert.equal(docs.items[1].file, 'docs/INDEX.md')
  assert.equal(docs.items.find((it) => it.path === 'usage/serve.md').area, 'usage')
  assert.deepEqual(docs.attachments, { '': ['proto.html'], usage: ['serve.html'] })
})

test('a Markdown book\'s tree has the book build\'s pages and nav: a page under images/ too, a link nowhere a heading', async (t) => {
  const wt = await mixed(t)
  writeFileSync(join(wt, 'docs/images/about.md'), '---\n---\n# About the images\n')
  writeFileSync(join(wt, 'docs/usage/nav.md'), '* Usage\n  * [Serving](serve.md)\n  * [The site](https://example.com/)\n')
  const [, docs] = await books.tree(wt)
  assert.deepEqual(mdNames(docs), [
    '*changes.md', '*INDEX.md', '**manual.md', '***manual-diagrams.md', '.Decisions', '*decisions/0001.md',
    '.Usage', '*usage/serve.md',
    '.Not in nav', '*images/about.md', '*orphan.md',
  ])
  assert.deepEqual(await books.removePage(wt, 'docs/images/about.md'), ['docs/images/about.md'])
})

test('the tree reads a Markdown book from its Catalog: the book build runs again only when a file comes or goes or, for the tree, a nav file changes', async (t) => {
  const wt = await mixed(t)
  let reads = 0
  const load = async () => {
    const m = await bookbuild()
    return { ...m, catalog: (...args) => { reads++; return m.catalog(...args) } }
  }
  const catalog = await new Catalog(wt, { ...DEFAULTS, books: ['manual', 'docs'] }, { load }).load()
  assert.equal(reads, 1)
  await catalog.sync({ nav: true })
  const [, docs] = await books.tree(wt, ['manual', 'docs'], { catalog })
  assert.equal(reads, 1)
  assert.equal(docs.items[1].path, 'INDEX.md')
  // A nav edited in place: a plain sync (a page saved) skips it; the tree's
  // sync reads the book again.
  writeFileSync(join(wt, 'docs/nav.md'), '- Decisions\n  - [](decisions/0001.md)\n- [](INDEX.md)\n')
  utimesSync(join(wt, 'docs/nav.md'), new Date(), new Date(Date.now() + 5000))
  await catalog.sync()
  assert.equal(reads, 1)
  await catalog.sync({ nav: true })
  assert.equal(reads, 2)
  const [, after] = await books.tree(wt, ['manual', 'docs'], { catalog })
  assert.deepEqual(mdNames(after).slice(0, 4), ['*changes.md', '.Decisions', '*decisions/0001.md', '*INDEX.md'])
})

test('a Markdown book that does not load is in the tree with no pages and why', async (t) => {
  const wt = await mixed(t)
  writeFileSync(join(wt, 'docs/book.yml'), 'name: architecture\nnav: [nav.md\n')
  const [manual, docs] = await books.tree(wt)
  assert.equal(manual.kind, 'asciidoc')
  assert.deepEqual([docs.book, docs.kind, docs.items, docs.areas], ['docs', 'markdown', [], []])
  assert.match(docs.error, /^docs\/book\.yml: /)
})

test('New page in a Markdown book writes its front matter and title and lists it in its area\'s nav.md', async (t) => {
  const wt = await mixed(t)
  const out = await books.newPage(wt, { book: 'docs', area: '', path: 'decisions/0002.md', title: 'ADR 2' }, { today: '2026-12-11' })
  assert.deepEqual(out, { file: 'docs/decisions/0002.md', touched: ['docs/decisions/0002.md', 'docs/nav.md'] })
  assert.equal(readFileSync(join(wt, 'docs/decisions/0002.md'), 'utf8'),
    '---\nsummary: \nread_when: \nowns: \nprereqs: \ntier: leaf\nupdated: 2026-12-11\n---\n# ADR 2\n')
  assert.equal(readFileSync(join(wt, 'docs/nav.md'), 'utf8'),
    '- [](INDEX.md)\n  - [The manual](manual.md)\n    - [](manual-diagrams.md)\n- Decisions\n  - [](decisions/0001.md)\n  - [](decisions/0002.md)\n')
  // After the last entry in the same folder, past its children, at its indent.
  await books.newPage(wt, { book: 'docs', area: '', path: 'faq.md', title: 'FAQ' })
  assert.match(readFileSync(join(wt, 'docs/nav.md'), 'utf8'), /^ {4}- \[\]\(manual-diagrams\.md\)\n {4}- \[\]\(faq\.md\)\n- Decisions/m)
  // In another area, its path is the area's, and its marker is the nav's.
  await books.newPage(wt, { book: 'docs', area: 'usage', path: 'keys/rotate.md', title: 'Rotating keys' })
  assert.equal(readFileSync(join(wt, 'docs/usage/nav.md'), 'utf8'), '* Usage\n  * [Serving](serve.md)\n* [](keys/rotate.md)\n')
  assert.ok(existsSync(join(wt, 'docs/usage/keys/rotate.md')))
  const [, docs] = await books.tree(wt)
  assert.ok(mdNames(docs).includes('*decisions/0002.md'))
  assert.ok(mdNames(docs).includes('*usage/keys/rotate.md'))
})

test('New page in the Markdown manual takes its id and conventions', async (t) => {
  const files = Object.fromEntries(Object.entries(MIXED).filter(([f]) => f.startsWith('docs/')).map(([f, v]) => [f.replace(/^docs\//, 'manual/'), v]))
  files['manual/book.yml'] = 'name: jam\ntitle: Jam manual\nnav: [nav.md, usage/nav.md]\n'
  const { root } = fixture(t, { files })
  await topics.open(root, { topic: 'x', title: 'X' }, { log: () => {} })
  const wt = topics.worktree(root, 'x')
  await books.newPage(wt, { book: 'manual', area: 'usage', path: 'keys.md', title: 'Keys' })
  assert.equal(readFileSync(join(wt, 'manual/usage/keys.md'), 'utf8'), '---\nid: usage/keys\nconventions: []\n---\n# Keys\n')
})

test('New page in a Markdown book refuses a page that exists, a bad path, or an area the book lacks', async (t) => {
  const wt = await mixed(t)
  await assert.rejects(books.newPage(wt, { book: 'docs', area: '', path: 'INDEX.md', title: 'T' }), /exists/)
  await assert.rejects(books.newPage(wt, { book: 'docs', area: '', path: '../x.md', title: 'T' }), /page path/)
  await assert.rejects(books.newPage(wt, { book: 'docs', area: '', path: 'x.adoc', title: 'T' }), /page path/)
  await assert.rejects(books.newPage(wt, { book: 'docs', area: 'usage', path: 'nav.md', title: 'T' }), /page path/)
  await assert.rejects(books.newPage(wt, { book: 'docs', area: 'nope', path: 'x.md', title: 'T' }), /no area "nope"/)
})

test('Remove in a Markdown book deletes the page and its nav entry, moving its children up', async (t) => {
  const wt = await mixed(t)
  assert.deepEqual(await books.removePage(wt, 'docs/manual.md'), ['docs/manual.md', 'docs/nav.md'])
  assert.equal(existsSync(join(wt, 'docs/manual.md')), false)
  assert.equal(readFileSync(join(wt, 'docs/nav.md'), 'utf8'),
    '- [](INDEX.md)\n  - [](manual-diagrams.md)\n- Decisions\n  - [](decisions/0001.md)\n')
  assert.deepEqual(await books.removePage(wt, 'docs/usage/serve.md'), ['docs/usage/serve.md', 'docs/usage/nav.md'])
  assert.equal(readFileSync(join(wt, 'docs/usage/nav.md'), 'utf8'), '* Usage\n')
  // A page no nav lists changes no nav.
  assert.deepEqual(await books.removePage(wt, 'docs/orphan.md'), ['docs/orphan.md'])
})

test('Remove and page paths stay inside a Markdown book', async (t) => {
  const wt = await mixed(t)
  await assert.rejects(books.removePage(wt, 'docs/nope.md'), /does not exist/)
  await assert.rejects(books.removePage(wt, 'docs/nav.md'), /not a page/)
  await assert.rejects(books.removePage(wt, 'docs/attachments/proto.html'), /not a page/)
  assert.equal(books.pageFile(wt, 'docs/usage/serve.md'), join(wt, 'docs/usage/serve.md'))
  assert.equal(books.pageFile(wt, 'docs/attachments/proto.html'), join(wt, 'docs/attachments/proto.html'))
  assert.throws(() => books.pageFile(wt, 'docs'), /not a book file/)
  assert.throws(() => books.pageFile(wt, 'docs/../README'), /not a book file/)
})
