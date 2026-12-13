import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { describe, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { apply, remove, Refusal } from '../requests/apply.js'
import { findAnchors, enclosedHash, model, pageHash } from '../requests/model.js'

const FIXTURE = fileURLToPath(new URL('fixture-requests-apply', import.meta.url))
const RUN = 'metafore/books/guide/run.md'
const yml = (id) => `metafore/requests/${id}/request.yml`

// The temporary folders made here, removed when the tests exit.
const made = []
process.on('exit', () => {
  for (const dir of made) fs.rmSync(dir, { recursive: true, force: true })
})

// repo returns a new temporary copy of the fixture, or, given files ({path:
// text}), a new temporary tree of them.
function repo (files) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'requests-apply-'))
  made.push(dir)
  if (!files) fs.cpSync(FIXTURE, dir, { recursive: true })
  for (const [p, text] of Object.entries(files ?? {})) {
    fs.mkdirSync(path.dirname(path.join(dir, p)), { recursive: true })
    fs.writeFileSync(path.join(dir, p), text)
  }
  return dir
}

const read = (dir, p) => fs.readFileSync(path.join(dir, p), 'utf8')
const exists = (dir, p) => fs.existsSync(path.join(dir, p))

// snapshot returns every file under dir, by its path, with its text.
function snapshot (dir) {
  const out = {}
  for (const e of fs.readdirSync(dir, { recursive: true, withFileTypes: true })) {
    if (e.isFile()) out[path.relative(dir, path.join(e.parentPath, e.name))] = fs.readFileSync(path.join(e.parentPath, e.name), 'utf8')
  }
  return out
}

// replace replaces each [from, to] in text, failing when from isn't there once.
function replace (text, ...pairs) {
  for (const [from, to] of pairs) {
    assert.equal(text.split(from).length, 2, `"${from}" is in the text once`)
    text = text.replace(from, () => to)
  }
  return text
}

// refused asserts that fn throws a Refusal whose reasons match res, and that
// it left dir as it was.
function refused (dir, fn, ...res) {
  const before = snapshot(dir)
  assert.throws(fn, (e) => {
    assert.ok(e instanceof Refusal, e.message)
    assert.equal(e.reasons.length, res.length, e.message)
    res.forEach((re, i) => assert.match(e.reasons[i], re))
    return true
  })
  assert.deepEqual(snapshot(dir), before)
}

// applied returns page after Apply of request R, whose slots ({id: text})
// are anchored in it; a null text is a delete's.
function applied (page, slots) {
  const { anchors } = findAnchors(page)
  let y = 'title: R\nchangelog: R\nslots:\n'
  for (const [id, text] of Object.entries(slots)) {
    const a = anchors.find((x) => x.id === id)
    y += `  ${id}:\n` + (a.inner ? `    anchored: ${enclosedHash(page, anchors, a)}\n` : '') + (text !== null ? `    text: ${JSON.stringify(text)}\n` : '')
  }
  const dir = repo({ 'metafore/books/a.md': page, [yml('R')]: y })
  apply(dir, 'R')
  return read(dir, 'metafore/books/a.md')
}

// removed returns page after Remove of request R, whose anchors are in it.
function removed (page) {
  const dir = repo({ 'metafore/books/a.md': page, [yml('R')]: 'title: R\nchangelog: R\n' })
  remove(dir, 'R')
  return read(dir, 'metafore/books/a.md')
}

// The fixture's page, and its parts that the requests' anchors are.
const run = fs.readFileSync(path.join(FIXTURE, RUN), 'utf8')
const CHANGE_2 = ':::mf-change{req=COV-2000 id=2}\nInstall the tool:mf-insert{req=COV-2002 id=1},\nthen   run it twice.\n:::'
const DELETE_4 = '  :::mf-delete{req=COV-2000 id=4}\n  Remove this paragraph.\n  :::\n'
const QUOTE = '> :::mf-change{req=COV-2003 id=1}\n> Old quote.\n> :::'

describe('apply', () => {
  test('puts each slot\'s text in place, and leaves every other byte as it was', () => {
    const dir = repo()
    const before = snapshot(dir)
    const out = apply(dir, 'COV-2000')
    assert.equal(read(dir, RUN), replace(run,
      [':mf-change[the old check]{req=COV-2000 id=1}', 'the new check'],
      [CHANGE_2, 'Install the tool,\nthen run it :mf-change[twice]{req=COV-2001 id=1}.\n\nCheck its output.'],
      // A blank line keeps it from joining the paragraph above.
      ['  \n::mf-insert{req=COV-2000 id=3}', '  \n\nA paragraph inserted.'],
      [DELETE_4, ''],
      [':mf-insert{req=COV-2000 id=5}', ', inserted,']))
    // The anchor in code isn't one, and stays.
    assert.match(read(dir, RUN), /code is never an anchor\]\{req=COV-2000 id=9\}/)
    assert.deepEqual(out, {
      written: [RUN, 'metafore/books/guide/new.md'],
      deleted: ['metafore/books/guide/old.md', 'metafore/requests/COV-2000']
    })
    // The other requests are as they were.
    for (const id of ['COV-2001', 'COV-2002', 'COV-2003', 'COV-2004', 'fixes']) assert.equal(read(dir, yml(id)), before[yml(id)])
  })

  test('copies the new pages, removes the listed pages, and deletes the directory', () => {
    const dir = repo()
    apply(dir, 'COV-2000')
    assert.equal(read(dir, 'metafore/books/guide/new.md'), read(FIXTURE, 'metafore/requests/COV-2000/guide/new.md'))
    assert.ok(!exists(dir, 'metafore/books/guide/old.md'))
    assert.ok(!exists(dir, 'metafore/requests/COV-2000'))
  })

  test('drops the anchors of a request in conflict with it, with the text it replaces', () => {
    const dir = repo()
    apply(dir, 'COV-2000')
    const m = model(dir)
    assert.ok(!m.anchors.some((a) => a.req === 'COV-2002'))
    assert.deepEqual(m.states.get('COV-2002').unanchored, ['1'])
  })

  test('an after pair: the later request\'s anchors land in the page, and it applies next', () => {
    const dir = repo()
    refused(dir, () => apply(dir, 'COV-2001'), /^it's after COV-2000, still open$/)
    apply(dir, 'COV-2000')
    assert.equal(model(dir).states.get('COV-2001').ready, true)
    const landed = read(dir, RUN)
    apply(dir, 'COV-2001')
    assert.equal(read(dir, RUN), replace(landed, [':mf-change[twice]{req=COV-2001 id=1}', 'once']))
    assert.ok(!exists(dir, 'metafore/requests/COV-2001'))
  })

  test('a container in a block quote keeps the quote\'s markers on each line', () => {
    const dir = repo()
    apply(dir, 'COV-2003')
    assert.equal(read(dir, RUN), replace(run, [QUOTE, '> New quote,\n> on two lines.\n>\n> And a second paragraph.']))
  })

  test('a standing request keeps its directory, with its slots emptied', () => {
    const dir = repo()
    const out = apply(dir, 'fixes')
    assert.equal(read(dir, RUN), replace(run, [':mf-change[a fix]{req=fixes id=1}', 'one fix']))
    assert.equal(read(dir, yml('fixes')), 'title: Fixes\nchangelog: Fixed typos and wording\nstanding: true\nslots: {}\n# The end.\n')
    assert.deepEqual(out, { written: [RUN, yml('fixes')], deleted: [] })
    assert.equal(model(dir).requests.get('fixes').slots.size, 0)
  })

  test('a standing request\'s new pages and removed pages leave its directory', () => {
    const old = '# Old\n'
    const dir = repo({
      'metafore/books/a.md': 'Text.\n',
      'metafore/books/old.md': old,
      'metafore/requests/fixes/request.yml': `title: Fixes\nchangelog: Fixes\nstanding: true\nremoves:\n  old.md: ${pageHash(old)}\n`,
      'metafore/requests/fixes/sub/new.md': '# New\n'
    })
    apply(dir, 'fixes')
    assert.equal(read(dir, 'metafore/books/sub/new.md'), '# New\n')
    assert.ok(!exists(dir, 'metafore/books/old.md'))
    assert.deepEqual(Object.keys(snapshot(path.join(dir, 'metafore/requests'))), ['fixes/request.yml'])
    assert.equal(read(dir, yml('fixes')), 'title: Fixes\nchangelog: Fixes\nstanding: true\nremoves: {}\n')
  })

  test('inline and block anchors in a list item', () => {
    const page = '* Item :mf-change[one]{req=R id=1}\n\n  :::mf-change{req=R id=2}\n  Old.\n  :::\n* Next\n'
    const { anchors } = findAnchors(page)
    const dir = repo({
      'metafore/books/a.md': page,
      [yml('R')]: `title: R\nchangelog: R\nslots:\n  1:\n    anchored: ${enclosedHash(page, anchors, anchors[0])}\n    text: two\n` +
        `  2:\n    anchored: ${enclosedHash(page, anchors, anchors[1])}\n    text: |\n      New,\n      on two lines.\n`
    })
    apply(dir, 'R')
    assert.equal(read(dir, 'metafore/books/a.md'), '* Item two\n\n  New,\n  on two lines.\n* Next\n')
  })

  test('block text goes in as blocks, apart from the paragraphs next to it', () => {
    assert.equal(applied('Para one.\n::mf-insert{req=R id=1}\nPara two.\n', { 1: 'Inserted.' }), 'Para one.\n\nInserted.\n\nPara two.\n')
    assert.equal(applied(':::mf-change{req=R id=1}\nOld.\n:::\nNext para.\n', { 1: 'New.' }), 'New.\n\nNext para.\n')
    assert.equal(applied('One.\n:::mf-delete{req=R id=1}\nTwo.\n:::\nThree.\n', { 1: null }), 'One.\n\nThree.\n')
    // A list stays tight.
    assert.equal(applied('* a\n::mf-insert{req=R id=1}\n* b\n', { 1: '* new' }), '* a\n* new\n* b\n')
    // An ordered item not at 1, or an empty item, doesn't interrupt a paragraph.
    assert.equal(applied('Para.\n::mf-insert{req=R id=1}\n', { 1: '2. two' }), 'Para.\n\n2. two\n')
    assert.equal(applied('Para.\n::mf-insert{req=R id=1}\n', { 1: '*' }), 'Para.\n\n*\n')
    // An item follows the one above, its continuation line and all.
    assert.equal(applied('1. a\n   cont.\n::mf-insert{req=R id=1}\n', { 1: '2. b' }), '1. a\n   cont.\n2. b\n')
  })

  test('a delete that is all a list item holds takes the item', () => {
    assert.equal(applied('* a\n* :::mf-delete{req=R id=1}\n  Gone.\n  :::\n* b\n', { 1: null }), '* a\n* b\n')
    // An item that holds more keeps its marker.
    assert.equal(applied('* a\n* :::mf-delete{req=R id=1}\n  Gone.\n  :::\n\n  More.\n* b\n', { 1: null }), '* a\n* \n\n  More.\n* b\n')
  })

  test('a line indented with a tab into a list item keeps the item, as tabs reach stops of 4', () => {
    assert.equal(removed('* a\n* ::mf-insert{req=R id=1}\n\n\tMore.\n* b\n'), '* a\n* \n\n\tMore.\n* b\n')
    assert.equal(removed('*\t::mf-insert{req=R id=1}\n\n\tMore.\n* b\n'), '*\t\n\n\tMore.\n* b\n')
  })

  test('a page with CRLF line endings keeps them', () => {
    assert.equal(applied('Para one.\r\n\r\n::mf-insert{req=R id=1}\r\n\r\nPara two.\r\n', { 1: 'A,\nB.' }), 'Para one.\r\n\r\nA,\r\nB.\r\n\r\nPara two.\r\n')
    assert.equal(applied('One.\r\n:::mf-delete{req=R id=1}\r\nTwo.\r\n:::\r\nThree.\r\n', { 1: null }), 'One.\r\n\r\nThree.\r\n')
  })

  test('a delete in a block quote takes its lines, markers and all', () => {
    assert.equal(applied('> Quoted.\n> :::mf-delete{req=R id=1}\n> Gone.\n> :::\n> More.\n', { 1: null }), '> Quoted.\n>\n> More.\n')
    assert.equal(applied('Text.\n\n> :::mf-delete{req=R id=1}\n> Gone.\n> :::\n\nEnd.\n', { 1: null }), 'Text.\n\n\nEnd.\n')
  })

  test('a page it both edits and removes is only removed', () => {
    const page = 'Text :mf-change[x]{req=R id=1}.\n'
    const { anchors } = findAnchors(page)
    const dir = repo({
      'metafore/books/a.md': page,
      [yml('R')]: `title: R\nchangelog: R\nremoves:\n  a.md: ${pageHash(page)}\nslots:\n  1:\n    anchored: ${enclosedHash(page, anchors, anchors[0])}\n    text: y\n`
    })
    assert.deepEqual(apply(dir, 'R'), { written: [], deleted: ['metafore/books/a.md', 'metafore/requests/R'] })
  })

  describe('refuses, and changes nothing', () => {
    test('a request in conflict', () => {
      const dir = repo()
      refused(dir, () => apply(dir, 'COV-2002'), /^it's in conflict with COV-2000$/)
    })

    test('a container anchor nested in a container with the same fence', () => {
      const page = ':::internal\nNote.\n\n:::mf-change{req=R id=1}\nOld.\n:::\n:::\n'
      const { anchors } = findAnchors(page)
      const dir = repo({
        'metafore/books/a.md': page,
        [yml('R')]: `title: R\nchangelog: R\nslots:\n  1:\n    anchored: ${enclosedHash(page, anchors, anchors[0])}\n    text: New.\n`
      })
      refused(dir, () => apply(dir, 'R'), /^it has format errors: R's anchor for slot 1 has no closing fence of its own/)
    })

    test('a nested container anchor applies cleanly once the outer fence is longer', () => {
      assert.equal(applied('::::internal\nNote.\n\n:::mf-change{req=R id=1}\nOld.\n:::\n::::\n', { 1: 'New.' }), '::::internal\nNote.\n\nNew.\n\n::::\n')
    })

    test('a stale slot', () => {
      const dir = repo()
      refused(dir, () => apply(dir, 'COV-2004'), /^slot 1 is stale/)
    })

    test('a removed page that has changed, or is gone', () => {
      const dir = repo()
      fs.appendFileSync(path.join(dir, 'metafore/books/guide/old.md'), 'More.\n')
      refused(dir, () => apply(dir, 'COV-2000'), /^the page it removes, guide\/old\.md, has changed$/)
      fs.rmSync(path.join(dir, 'metafore/books/guide/old.md'))
      refused(dir, () => apply(dir, 'COV-2000'), /^the page it removes, guide\/old\.md, isn't there$/)
    })

    test('a request after an open request', () => {
      const dir = repo()
      refused(dir, () => apply(dir, 'COV-2001'), /^it's after COV-2000, still open$/)
    })

    test('a slot with no anchor', () => {
      const dir = repo({ 'metafore/books/a.md': 'Text.\n', [yml('R')]: 'title: R\nchangelog: R\nslots:\n  1:\n    text: more\n' })
      refused(dir, () => apply(dir, 'R'), /^its slot 1 has no anchor$/)
    })

    test('anchors in a request\'s slot text, without being after it', () => {
      const dir = repo({
        'metafore/books/a.md': '::mf-insert{req=A id=1}\n',
        [yml('A')]: 'title: A\nchangelog: A\nslots:\n  1:\n    text: |\n      Text :mf-insert{req=B id=1}.\n',
        [yml('B')]: 'title: B\nchangelog: B\nslots:\n  1:\n    text: more\n'
      })
      refused(dir, () => apply(dir, 'B'), /^its anchors are in A's slot text, but it isn't after it$/)
    })

    test('format errors', () => {
      const dir = repo({ 'metafore/books/a.md': ':mf-insert{req=R id=1} :mf-insert{req=R id=1}\n', [yml('R')]: 'title: R\nchangelog: R\nslots:\n  1:\n    text: more\n' })
      refused(dir, () => apply(dir, 'R'), /^it has format errors: R has two anchors with slot id 1$/)
    })

    test('a new page that\'s already in the books', () => {
      const dir = repo({
        'metafore/books/a.md': 'Text.\n',
        [yml('R')]: 'title: R\nchangelog: R\n',
        'metafore/requests/R/a.md': 'New.\n'
      })
      refused(dir, () => apply(dir, 'R'), /^its new file a\.md is already in the books$/)
    })

    test('a new page that needs a folder where the books have a file', () => {
      const dir = repo({
        'metafore/books/guide': 'A file.\n',
        [yml('R')]: 'title: R\nchangelog: R\n',
        'metafore/requests/R/guide/new.md': 'New.\n'
      })
      refused(dir, () => apply(dir, 'R'), /^its new file guide\/new\.md needs a folder where the books have a file, guide$/)
    })

    test('a request that isn\'t there, or can\'t be read', () => {
      const dir = repo({ 'metafore/books/a.md': 'Text.\n', [yml('R')]: 'title: [R\n' })
      refused(dir, () => apply(dir, 'COV-9'), /^there's no request COV-9 in metafore\/requests$/)
      refused(dir, () => apply(dir, 'R'), /^its request\.yml can't be read$/)
    })
  })
})

describe('remove', () => {
  test('strips the request\'s anchors, keeps the as-is text, and leaves every other byte as it was', () => {
    const dir = repo()
    remove(dir, 'COV-2001')
    const out = remove(dir, 'COV-2000')
    assert.equal(read(dir, RUN), replace(run,
      [':mf-change[the old check]{req=COV-2000 id=1}', 'the old check'],
      [CHANGE_2, 'Install the tool:mf-insert{req=COV-2002 id=1},\nthen   run it twice.'],
      ['::mf-insert{req=COV-2000 id=3}\n', ''],
      [DELETE_4, '  Remove this paragraph.\n'],
      [':mf-insert{req=COV-2000 id=5}', '']))
    assert.deepEqual(out, { written: [RUN], deleted: ['metafore/requests/COV-2000'] })
    // Its new page isn't copied, and the page it removes stays.
    assert.ok(!exists(dir, 'metafore/books/guide/new.md'))
    assert.ok(exists(dir, 'metafore/books/guide/old.md'))
  })

  test('strips its anchors in another request\'s slot text, editing only them in that request.yml', () => {
    const dir = repo()
    const before = read(dir, yml('COV-2000'))
    const out = remove(dir, 'COV-2001')
    assert.equal(read(dir, yml('COV-2000')), replace(before, [':mf-change[twice]{req=COV-2001 id=1}', 'twice']))
    assert.equal(read(dir, RUN), run)
    assert.deepEqual(out, { written: [yml('COV-2000')], deleted: ['metafore/requests/COV-2001'] })
  })

  test('strips a block anchor from a literal block with its line, indentation and all', () => {
    const dir = repo({
      'metafore/books/a.md': '::mf-insert{req=A id=1}\n',
      [yml('A')]: 'title: A\nchangelog: A\nslots:\n  1:\n    text: |\n      Before.\n      ::mf-insert{req=B id=1}\n\n      After.\n',
      [yml('B')]: 'title: B\nchangelog: B\nafter: [A]\nslots:\n  1:\n    text: x\n'
    })
    remove(dir, 'B')
    assert.equal(read(dir, yml('A')), 'title: A\nchangelog: A\nslots:\n  1:\n    text: |\n      Before.\n\n      After.\n')
  })

  test('block anchors leave the paragraphs next to them apart, and a list tight', () => {
    assert.equal(removed('Para one.\n::mf-insert{req=R id=1}\nPara two.\n'), 'Para one.\n\nPara two.\n')
    assert.equal(removed('One.\n:::mf-delete{req=R id=1}\nTwo.\n:::\nThree.\n'), 'One.\n\nTwo.\n\nThree.\n')
    assert.equal(removed('* a\n::mf-insert{req=R id=1}\n* b\n'), '* a\n* b\n')
    assert.equal(removed('1. a\n::mf-insert{req=R id=1}\n2. b\n'), '1. a\n2. b\n')
    assert.equal(removed('* a\n* ::mf-insert{req=R id=1}\n* b\n'), '* a\n* b\n')
    assert.equal(removed('* :::mf-change{req=R id=1}\n  Old.\n  :::\n* b\n'), '* Old.\n* b\n')
    assert.equal(removed('1. a\n   cont.\n::mf-insert{req=R id=1}\n2. b\n'), '1. a\n   cont.\n2. b\n')
    assert.equal(removed('* a\n* ::mf-insert{req=R id=1}\n\n  More.\n* b\n'), '* a\n* \n\n  More.\n* b\n')
    assert.equal(removed('> A.\n>\n> ::mf-insert{req=R id=1}\n'), '> A.\n>\n')
    assert.equal(removed('One.\r\n:::mf-delete{req=R id=1}\r\nTwo.\r\n:::\r\nThree.\r\n'), 'One.\r\n\r\nTwo.\r\n\r\nThree.\r\n')
  })

  test('an inline insert alone on its line goes with its line, and leaves its paragraph whole', () => {
    assert.equal(removed('First line of a paragraph\n:mf-insert{req=R id=1}\nsecond line of it.\n'), 'First line of a paragraph\nsecond line of it.\n')
    assert.equal(removed('* item\n  :mf-insert{req=R id=1}\n  cont.\n'), '* item\n  cont.\n')
  })

  test('an inline anchor at the end of a list item\'s line keeps the item\'s text', () => {
    assert.equal(removed('- foo :mf-insert{req=R id=1}\n- bar\n'), '- foo \n- bar\n')
    assert.equal(removed('1. Run the tool :mf-insert{req=R id=1}\n2. Done.\n'), '1. Run the tool \n2. Done.\n')
    assert.equal(removed('- foo :mf-change[]{req=R id=1}\n- bar\n'), '- foo \n- bar\n')
    const dir = repo({
      'metafore/books/a.md': '::mf-insert{req=A id=1}\n',
      [yml('A')]: 'title: A\nchangelog: A\nslots:\n  1:\n    text: |\n      - keep me :mf-insert{req=B id=1}\n      - other\n',
      [yml('B')]: 'title: B\nchangelog: B\nafter: [A]\nslots:\n  1:\n    text: x\n'
    })
    remove(dir, 'B')
    assert.equal(read(dir, yml('A')), 'title: A\nchangelog: A\nslots:\n  1:\n    text: |\n      - keep me \n      - other\n')
  })

  test('in a block quote inside another request\'s change, leaves that request ready', () => {
    const page = '> :::mf-change{req=X id=1}\n> Para.\n>\n> ::mf-insert{req=R id=1}\n> More.\n> :::\n'
    const { anchors } = findAnchors(page)
    const dir = repo({
      'metafore/books/a.md': page,
      [yml('X')]: `title: X\nchangelog: X\nslots:\n  1:\n    anchored: ${enclosedHash(page, anchors, anchors[0])}\n    text: New.\n`,
      [yml('R')]: 'title: R\nchangelog: R\nslots:\n  1:\n    text: x\n'
    })
    remove(dir, 'R')
    assert.equal(read(dir, 'metafore/books/a.md'), '> :::mf-change{req=X id=1}\n> Para.\n>\n>\n> More.\n> :::\n')
    assert.equal(model(dir).states.get('X').ready, true)
  })

  test('strips an anchor on the last line of a literal block with no final newline', () => {
    const dir = repo({
      'metafore/books/a.md': '::mf-insert{req=A id=1}\n',
      [yml('A')]: 'title: A\nchangelog: A\nslots:\n  1:\n    text: |-\n      Before.\n      ::mf-insert{req=B id=1}\n',
      [yml('B')]: 'title: B\nchangelog: B\nafter: [A]\nslots:\n  1:\n    text: x\n'
    })
    remove(dir, 'B')
    assert.equal(read(dir, yml('A')), 'title: A\nchangelog: A\nslots:\n  1:\n    text: |-\n      Before.\n')
    // Written anew, as from a CRLF request.yml, the value keeps no final newline.
    const crlf = repo({
      'metafore/books/a.md': '::mf-insert{req=A id=1}\n',
      [yml('A')]: 'title: A\r\nchangelog: A\r\nslots:\r\n  1:\r\n    text: |-\r\n      Before.\r\n      ::mf-insert{req=B id=1}\r\n',
      [yml('B')]: 'title: B\nchangelog: B\nafter: [A]\nslots:\n  1:\n    text: x\n'
    })
    remove(crlf, 'B')
    assert.equal(model(crlf).requests.get('A').slots.get('1').text, 'Before.')
  })

  test('strips anchors in slot text that isn\'t a literal block', () => {
    const files = {
      'metafore/books/a.md': '::mf-insert{req=A id=1}\n::mf-insert{req=A id=2}\n::mf-insert{req=A id=3}\n',
      [yml('A')]: 'title: A\nchangelog: A\nslots:\n  1:\n    text: plain :mf-insert{req=B id=1}text\n' +
        '  2:\n    text: "quoted :mf-insert{req=B id=2}text"\n  3:\n    text: >\n      folded :mf-insert{req=B id=3}text\n      here\n',
      [yml('B')]: 'title: B\nchangelog: B\nafter: [A]\nslots:\n  1:\n    text: x\n  2:\n    text: x\n  3:\n    text: x\n'
    }
    const dir = repo(files)
    remove(dir, 'B')
    assert.equal(read(dir, yml('A')), 'title: A\nchangelog: A\nslots:\n  1:\n    text: plain text\n' +
      '  2:\n    text: "quoted text"\n  3:\n    text: "folded text here\\n"\n')
  })

  test('strips a request in conflict from inside another request\'s anchor', () => {
    const dir = repo()
    remove(dir, 'COV-2002')
    assert.equal(read(dir, RUN), replace(run, [':mf-insert{req=COV-2002 id=1}', '']))
    assert.equal(model(dir).states.get('COV-2000').ready, true)
  })

  test('strips a block anchor of a standing request, and deletes its directory', () => {
    const page = 'One.\n\n:::mf-delete{req=fixes id=1}\nTwo.\n:::\n\n::mf-insert{req=fixes id=2}\n'
    const dir = repo({ 'metafore/books/a.md': page, [yml('fixes')]: 'title: Fixes\nchangelog: Fixes\nstanding: true\n' })
    remove(dir, 'fixes')
    assert.equal(read(dir, 'metafore/books/a.md'), 'One.\n\nTwo.\n\n')
    assert.ok(!exists(dir, 'metafore/requests/fixes'))
  })

  test('removes a request whose request.yml can\'t be read', () => {
    const dir = repo({ 'metafore/books/a.md': 'A :mf-change[b]{req=R id=1} c.\n', [yml('R')]: 'title: [R\n' })
    remove(dir, 'R')
    assert.equal(read(dir, 'metafore/books/a.md'), 'A b c.\n')
    assert.ok(!exists(dir, 'metafore/requests/R'))
  })

  describe('refuses, and changes nothing', () => {
    test('a request another request is after', () => {
      const dir = repo()
      refused(dir, () => remove(dir, 'COV-2000'), /^COV-2001 is after it$/)
    })

    test('a request that isn\'t there', () => {
      const dir = repo()
      refused(dir, () => remove(dir, 'COV-9'), /^there's no request COV-9 in metafore\/requests$/)
    })
  })
})
