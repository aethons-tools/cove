// apply.mjs: writes apply/golden.json, what protophor's own Apply and Remove
// (requests/apply.js) do to trees, which apply_test.go compares the Go code
// with: the cases of protophor's requests-apply.test.js, and every request of
// its apply fixture applied and removed. Run it from the repository's root,
// as gen.mjs is run:
//
//   node internal/books/anchors/testdata/apply.mjs
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'
import { apply, remove, Refusal } from '../../../../third_party/protophor/bookbuild/requests/apply.js'
import { enclosedHash, findAnchors, pageHash } from '../../../../third_party/protophor/bookbuild/requests/model.js'

const here = path.dirname(fileURLToPath(import.meta.url))
const FIXTURE = path.join(here, '../../../../third_party/protophor/bookbuild/test/fixture-requests-apply')
const yml = (id) => `metafore/requests/${id}/request.yml`

// files returns every file under dir, by its path, with its text.
function files (dir) {
  const out = {}
  for (const e of fs.readdirSync(dir, { recursive: true, withFileTypes: true })) {
    if (e.isFile()) out[path.relative(dir, path.join(e.parentPath, e.name)).split(path.sep).join('/')] = fs.readFileSync(path.join(e.parentPath, e.name), 'utf8')
  }
  return out
}

const cases = []
// run records command (apply or remove) of request id on a tree of files.
function run (name, tree, command, id) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'apply-golden-'))
  try {
    for (const [p, text] of Object.entries(tree)) {
      fs.mkdirSync(path.dirname(path.join(dir, p)), { recursive: true })
      fs.writeFileSync(path.join(dir, p), text)
    }
    const c = { name, files: tree, command, id }
    try {
      const out = (command === 'apply' ? apply : remove)(dir, id)
      const after = files(dir)
      c.written = Object.fromEntries(out.written.map((p) => [p, after[p]]))
      c.deleted = out.deleted
    } catch (e) {
      if (!(e instanceof Refusal)) throw e
      c.refused = e.reasons
    }
    cases.push(c)
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
}

const fixture = files(FIXTURE)
for (const id of ['COV-2000', 'COV-2001', 'COV-2002', 'COV-2003', 'COV-2004', 'fixes', 'COV-9']) {
  run(`fixture apply ${id}`, fixture, 'apply', id)
  run(`fixture remove ${id}`, fixture, 'remove', id)
}
// COV-2001 once COV-2000 has landed.
{
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'apply-golden-'))
  fs.cpSync(FIXTURE, dir, { recursive: true })
  apply(dir, 'COV-2000')
  const landed = files(dir)
  fs.rmSync(dir, { recursive: true, force: true })
  run('fixture apply COV-2001 after COV-2000', landed, 'apply', 'COV-2001')
  run('fixture remove COV-2002 after COV-2000', landed, 'remove', 'COV-2002')
}
// The fixture with old.md changed, then gone.
run('removed page changed', { ...fixture, 'metafore/books/guide/old.md': fixture['metafore/books/guide/old.md'] + 'More.\n' }, 'apply', 'COV-2000')
{
  const gone = { ...fixture }
  delete gone['metafore/books/guide/old.md']
  run('removed page gone', gone, 'apply', 'COV-2000')
}

// applied runs Apply of request R on page, whose slots ({id: text}) are
// anchored in it; a null text is a delete's.
function applied (name, page, slots) {
  const { anchors } = findAnchors(page)
  let y = 'title: R\nchangelog: R\nslots:\n'
  for (const [id, text] of Object.entries(slots)) {
    const a = anchors.find((x) => x.id === id)
    y += `  ${id}:\n` + (a.inner ? `    anchored: ${enclosedHash(page, anchors, a)}\n` : '') + (text !== null ? `    text: ${JSON.stringify(text)}\n` : '')
  }
  run(name, { 'metafore/books/a.md': page, [yml('R')]: y }, 'apply', 'R')
}
const removed = (name, page) => run(name, { 'metafore/books/a.md': page, [yml('R')]: 'title: R\nchangelog: R\n' }, 'remove', 'R')

{
  const old = '# Old\n'
  run('standing new and removed pages', {
    'metafore/books/a.md': 'Text.\n',
    'metafore/books/old.md': old,
    'metafore/requests/fixes/request.yml': `title: Fixes\nchangelog: Fixes\nstanding: true\nremoves:\n  old.md: ${pageHash(old)}\n`,
    'metafore/requests/fixes/sub/new.md': '# New\n'
  }, 'apply', 'fixes')
}
{
  const page = '* Item :mf-change[one]{req=R id=1}\n\n  :::mf-change{req=R id=2}\n  Old.\n  :::\n* Next\n'
  const { anchors } = findAnchors(page)
  run('list item anchors', {
    'metafore/books/a.md': page,
    [yml('R')]: `title: R\nchangelog: R\nslots:\n  1:\n    anchored: ${enclosedHash(page, anchors, anchors[0])}\n    text: two\n` +
      `  2:\n    anchored: ${enclosedHash(page, anchors, anchors[1])}\n    text: |\n      New,\n      on two lines.\n`
  }, 'apply', 'R')
}
applied('insert apart', 'Para one.\n::mf-insert{req=R id=1}\nPara two.\n', { 1: 'Inserted.' })
applied('change apart', ':::mf-change{req=R id=1}\nOld.\n:::\nNext para.\n', { 1: 'New.' })
applied('delete apart', 'One.\n:::mf-delete{req=R id=1}\nTwo.\n:::\nThree.\n', { 1: null })
applied('list tight', '* a\n::mf-insert{req=R id=1}\n* b\n', { 1: '* new' })
applied('ordered not at 1', 'Para.\n::mf-insert{req=R id=1}\n', { 1: '2. two' })
applied('empty item', 'Para.\n::mf-insert{req=R id=1}\n', { 1: '*' })
applied('item continuation', '1. a\n   cont.\n::mf-insert{req=R id=1}\n', { 1: '2. b' })
applied('delete whole item', '* a\n* :::mf-delete{req=R id=1}\n  Gone.\n  :::\n* b\n', { 1: null })
applied('delete item keeps marker', '* a\n* :::mf-delete{req=R id=1}\n  Gone.\n  :::\n\n  More.\n* b\n', { 1: null })
removed('tab item', '* a\n* ::mf-insert{req=R id=1}\n\n\tMore.\n* b\n')
removed('tab item marker', '*\t::mf-insert{req=R id=1}\n\n\tMore.\n* b\n')
applied('crlf insert', 'Para one.\r\n\r\n::mf-insert{req=R id=1}\r\n\r\nPara two.\r\n', { 1: 'A,\nB.' })
applied('crlf delete', 'One.\r\n:::mf-delete{req=R id=1}\r\nTwo.\r\n:::\r\nThree.\r\n', { 1: null })
applied('quote delete', '> Quoted.\n> :::mf-delete{req=R id=1}\n> Gone.\n> :::\n> More.\n', { 1: null })
applied('quote delete apart', 'Text.\n\n> :::mf-delete{req=R id=1}\n> Gone.\n> :::\n\nEnd.\n', { 1: null })
applied('inline multi-line in quote', '> Say :mf-change[hi]{req=R id=1} there.\n', { 1: 'hello\nand more' })
{
  const page = 'Text :mf-change[x]{req=R id=1}.\n'
  const { anchors } = findAnchors(page)
  run('edits and removes', {
    'metafore/books/a.md': page,
    [yml('R')]: `title: R\nchangelog: R\nremoves:\n  a.md: ${pageHash(page)}\nslots:\n  1:\n    anchored: ${enclosedHash(page, anchors, anchors[0])}\n    text: y\n`
  }, 'apply', 'R')
}
run('unanchored', { 'metafore/books/a.md': 'Text.\n', [yml('R')]: 'title: R\nchangelog: R\nslots:\n  1:\n    text: more\n' }, 'apply', 'R')
run('two unanchored', { 'metafore/books/a.md': 'Text.\n', [yml('R')]: 'title: R\nchangelog: R\nslots:\n  1:\n    text: more\n  2:\n    text: more\n' }, 'apply', 'R')
run('not after', {
  'metafore/books/a.md': '::mf-insert{req=A id=1}\n',
  [yml('A')]: 'title: A\nchangelog: A\nslots:\n  1:\n    text: |\n      Text :mf-insert{req=B id=1}.\n',
  [yml('B')]: 'title: B\nchangelog: B\nslots:\n  1:\n    text: more\n'
}, 'apply', 'B')
run('format errors', { 'metafore/books/a.md': ':mf-insert{req=R id=1} :mf-insert{req=R id=1}\n', [yml('R')]: 'title: R\nchangelog: R\nslots:\n  1:\n    text: more\n' }, 'apply', 'R')
run('new page in the books', { 'metafore/books/a.md': 'Text.\n', [yml('R')]: 'title: R\nchangelog: R\n', 'metafore/requests/R/a.md': 'New.\n' }, 'apply', 'R')
run('new page needs a folder', { 'metafore/books/guide': 'A file.\n', [yml('R')]: 'title: R\nchangelog: R\n', 'metafore/requests/R/guide/new.md': 'New.\n' }, 'apply', 'R')
run('new image', { 'metafore/books/a.md': 'Text.\n', [yml('R')]: 'title: R\nchangelog: R\n', 'metafore/requests/R/images/a.png': 'PNG' }, 'apply', 'R')
run('unknown', { 'metafore/books/a.md': 'Text.\n', [yml('R')]: 'title: [R\n' }, 'apply', 'COV-9')
run('broken', { 'metafore/books/a.md': 'Text.\n', [yml('R')]: 'title: [R\n' }, 'apply', 'R')

run('strip literal block line', {
  'metafore/books/a.md': '::mf-insert{req=A id=1}\n',
  [yml('A')]: 'title: A\nchangelog: A\nslots:\n  1:\n    text: |\n      Before.\n      ::mf-insert{req=B id=1}\n\n      After.\n',
  [yml('B')]: 'title: B\nchangelog: B\nafter: [A]\nslots:\n  1:\n    text: x\n'
}, 'remove', 'B')
removed('para apart', 'Para one.\n::mf-insert{req=R id=1}\nPara two.\n')
removed('delete kept apart', 'One.\n:::mf-delete{req=R id=1}\nTwo.\n:::\nThree.\n')
removed('list tight', '* a\n::mf-insert{req=R id=1}\n* b\n')
removed('ordered tight', '1. a\n::mf-insert{req=R id=1}\n2. b\n')
removed('item insert', '* a\n* ::mf-insert{req=R id=1}\n* b\n')
removed('item change', '* :::mf-change{req=R id=1}\n  Old.\n  :::\n* b\n')
removed('item continuation', '1. a\n   cont.\n::mf-insert{req=R id=1}\n2. b\n')
removed('item keeps marker', '* a\n* ::mf-insert{req=R id=1}\n\n  More.\n* b\n')
removed('quote insert', '> A.\n>\n> ::mf-insert{req=R id=1}\n')
removed('crlf', 'One.\r\n:::mf-delete{req=R id=1}\r\nTwo.\r\n:::\r\nThree.\r\n')
removed('inline insert line', 'First line of a paragraph\n:mf-insert{req=R id=1}\nsecond line of it.\n')
removed('inline insert item line', '* item\n  :mf-insert{req=R id=1}\n  cont.\n')
removed('inline end of item', '- foo :mf-insert{req=R id=1}\n- bar\n')
removed('inline end of ordered item', '1. Run the tool :mf-insert{req=R id=1}\n2. Done.\n')
removed('empty change end of item', '- foo :mf-change[]{req=R id=1}\n- bar\n')
run('inline end of item in slot', {
  'metafore/books/a.md': '::mf-insert{req=A id=1}\n',
  [yml('A')]: 'title: A\nchangelog: A\nslots:\n  1:\n    text: |\n      - keep me :mf-insert{req=B id=1}\n      - other\n',
  [yml('B')]: 'title: B\nchangelog: B\nafter: [A]\nslots:\n  1:\n    text: x\n'
}, 'remove', 'B')
{
  const page = '> :::mf-change{req=X id=1}\n> Para.\n>\n> ::mf-insert{req=R id=1}\n> More.\n> :::\n'
  const { anchors } = findAnchors(page)
  run('quote inside another change', {
    'metafore/books/a.md': page,
    [yml('X')]: `title: X\nchangelog: X\nslots:\n  1:\n    anchored: ${enclosedHash(page, anchors, anchors[0])}\n    text: New.\n`,
    [yml('R')]: 'title: R\nchangelog: R\nslots:\n  1:\n    text: x\n'
  }, 'remove', 'R')
}
run('literal block no final newline', {
  'metafore/books/a.md': '::mf-insert{req=A id=1}\n',
  [yml('A')]: 'title: A\nchangelog: A\nslots:\n  1:\n    text: |-\n      Before.\n      ::mf-insert{req=B id=1}\n',
  [yml('B')]: 'title: B\nchangelog: B\nafter: [A]\nslots:\n  1:\n    text: x\n'
}, 'remove', 'B')
run('slot text not a literal block', {
  'metafore/books/a.md': '::mf-insert{req=A id=1}\n::mf-insert{req=A id=2}\n::mf-insert{req=A id=3}\n',
  [yml('A')]: 'title: A\nchangelog: A\nslots:\n  1:\n    text: plain :mf-insert{req=B id=1}text\n' +
    '  2:\n    text: "quoted :mf-insert{req=B id=2}text"\n  3:\n    text: >\n      folded :mf-insert{req=B id=3}text\n      here\n',
  [yml('B')]: 'title: B\nchangelog: B\nafter: [A]\nslots:\n  1:\n    text: x\n  2:\n    text: x\n  3:\n    text: x\n'
}, 'remove', 'B')
run('standing block anchors removed', { 'metafore/books/a.md': 'One.\n\n:::mf-delete{req=fixes id=1}\nTwo.\n:::\n\n::mf-insert{req=fixes id=2}\n', [yml('fixes')]: 'title: Fixes\nchangelog: Fixes\nstanding: true\n' }, 'remove', 'fixes')
run('remove broken', { 'metafore/books/a.md': 'A :mf-change[b]{req=R id=1} c.\n', [yml('R')]: 'title: [R\n' }, 'remove', 'R')
run('remove unknown', fixture, 'remove', 'COV-9')

fs.mkdirSync(path.join(here, 'apply'), { recursive: true })
fs.writeFileSync(path.join(here, 'apply', 'golden.json'), JSON.stringify(cases, null, 1) + '\n')
