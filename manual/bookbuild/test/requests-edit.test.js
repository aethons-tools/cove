import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { Refusal, dropAnchor, newRequest, nextSlot, placeAnchor, reanchor, writeRequest } from '../requests/edit.js'
import { analyze, findAnchors, hash, parseRequest } from '../requests/model.js'

// request returns an in-memory request in parseRequest's shape.
const request = (id, slots = {}, fields = {}) => ({
  id, title: `Title of ${id}`, changelog: `Changed ${id}`, standing: false, after: [], removes: new Map(), files: [], ...fields, slots: new Map(Object.entries(slots))
})

// span returns the offsets of the first occurrence of part in text.
const span = (text, part) => {
  const start = text.indexOf(part)
  assert.notEqual(start, -1, `${part} isn't in the text`)
  return { start, end: start + part.length }
}

// errors analyzes pages ({path: text}) and requests, and returns its findings
// as [level, code, req, slot], leaving out what nothing here is meant to fix.
function findings (pages, ...requests) {
  const r = analyze({ pages: new Map(Object.entries(pages)), requests: new Map(requests.map((q) => [q.id, q])) })
  return r.problems.map((p) => [p.level, p.code, p.req, p.slot])
}

// roundTrip parses what writeRequest writes for request, and returns it.
const roundTrip = (r) => {
  const parsed = parseRequest(r.id, writeRequest(r))
  assert.deepEqual(parsed.problems, [])
  return parsed.request
}

// refuses asserts that fn throws a Refusal whose reasons match reason.
const refuses = (fn, reason) => assert.throws(fn, (e) => e instanceof Refusal && reason.test(e.reasons.join('; ')))

const PAGE = `---
summary: A page
---
# Releases

Each release has *ship notes* and a tag.
It ships on Fridays.

* One item
* Two items

| a | b |
|---|---|
| c | d |

\`\`\`sh
just release
\`\`\`

Run \`just ship\` to ship.
`

describe('newRequest', () => {
  test('writes the title and changelog line, and no slots', () => {
    const text = newRequest({ title: 'Spec board: requests', changelog: 'The board writes `requests`' })
    assert.equal(text, 'title: "Spec board: requests"\nchangelog: The board writes `requests`\n')
    const { request: r, problems } = parseRequest('COV-1', text)
    assert.deepEqual(problems, [])
    assert.equal(r.slots.size, 0)
  })

  test('refuses what parseRequest would find a problem in', () => {
    refuses(() => newRequest({ title: '', changelog: 'x' }), /title must be text/)
    refuses(() => newRequest({ title: 'x', changelog: 'two\nlines' }), /changelog must be one line/)
  })
})

describe('writeRequest', () => {
  test('writes the fields in the format\'s order, the slots by id, and each slot\'s text as a literal block', () => {
    const r = request('COV-2', {
      10: { text: 'ten\n' },
      2: { anchored: `sha256:${'a'.repeat(64)}`, text: 'two\nlines' },
      x: { anchored: `sha256:${'b'.repeat(64)}` },
      1: { text: '  indented\n' }
    }, { standing: true, after: ['COV-1'], removes: new Map([['architecture/old.md', `sha256:${'c'.repeat(64)}`]]) })
    assert.equal(writeRequest(r), `title: Title of COV-2
changelog: Changed COV-2
standing: true
after:
  - COV-1
removes:
  architecture/old.md: sha256:${'c'.repeat(64)}
slots:
  1:
    text: |2
        indented
  2:
    anchored: sha256:${'a'.repeat(64)}
    text: |-
      two
      lines
  10:
    text: |
      ten
  x:
    anchored: sha256:${'b'.repeat(64)}
`)
    const back = roundTrip(r)
    assert.deepEqual([...back.slots.keys()], ['1', '2', '10', 'x'])
    for (const [id, s] of back.slots) assert.deepEqual(s, { anchored: r.slots.get(id).anchored, text: r.slots.get(id).text })
    assert.deepEqual([back.standing, back.after, [...back.removes]], [true, ['COV-1'], [...r.removes]])
  })

  test('leaves out standing and after when they are the defaults, and keeps slot text as it was', () => {
    const texts = ['', 'a', 'a\n\n\n', 'trailing  \nx\n', 'x\n  \ny\n', 'tab\there\n', 'é "q" #c: z\n', '- [ ] a\n', '  \n', ' ', '\n  x\n']
    const r = request('COV-3', Object.fromEntries(texts.map((t, i) => [String(i + 1), { text: t }])))
    const text = writeRequest(r)
    assert.doesNotMatch(text, /standing|after|removes/)
    assert.deepEqual([...roundTrip(r).slots.values()].map((s) => s.text), texts)
  })

  test('refuses a request with a field the format doesn\'t allow', () => {
    refuses(() => writeRequest(request('COV-4', { 1: { anchored: 'sha256:nope' } })), /anchored must be a sha256: hash/)
    refuses(() => writeRequest(request('COV-4', {}, { after: ['COV-4'] })), /can't name the request itself/)
  })
})

describe('nextSlot', () => {
  test('is one more than the highest slot id that is a number, or 1', () => {
    assert.equal(nextSlot(request('A')), '1')
    assert.equal(nextSlot(request('A', { 1: { text: 'a' }, 3: { text: 'b' }, 12: { text: 'c' }, x: { text: 'd' } })), '13')
    assert.equal(nextSlot(request('A', { x: { text: 'd' } })), '1')
  })
})

describe('placeAnchor', () => {
  test('a change within a line of text is inline, and its hash is what it encloses', () => {
    const r = placeAnchor(PAGE, { req: 'COV-9', slot: '1', kind: 'change', ...span(PAGE, 'and a tag') })
    assert.equal(r.form, 'inline')
    assert.equal(r.anchored, hash('and a tag'))
    assert.match(r.text, /^Each release has \*ship notes\* :mf-change\[and a tag\]\{req=COV-9 id=1\}\.$/m)
  })

  test('an inline change widens to cut no inline markup', () => {
    const r = placeAnchor(PAGE, { req: 'COV-9', slot: '1', kind: 'change', ...span(PAGE, 'notes* and') })
    assert.match(r.text, /^Each release has :mf-change\[\*ship notes\* and\]\{req=COV-9 id=1\} a tag\.$/m)
  })

  test('a change across blocks is a container around the whole blocks, with blank lines', () => {
    const { start } = span(PAGE, 'on Fridays')
    const r = placeAnchor(PAGE, { req: 'COV-9', slot: '2', kind: 'change', start, end: span(PAGE, 'One').end })
    assert.equal(r.form, 'container')
    assert.ok(r.text.includes(`# Releases

:::mf-change{req=COV-9 id=2}

Each release has *ship notes* and a tag.
It ships on Fridays.

* One item
* Two items

:::

| a | b |`), r.text)
    assert.equal(r.anchored, hash('Each release has *ship notes* and a tag. It ships on Fridays. * One item * Two items'))
  })

  test('a delete is a container, even within a line of text', () => {
    const r = placeAnchor('Before.\nKeep this.\n', { req: 'COV-9', slot: '3', kind: 'delete', start: 0, end: 3 })
    assert.equal(r.form, 'container')
    assert.equal(r.text, ':::mf-delete{req=COV-9 id=3}\n\nBefore.\nKeep this.\n\n:::\n')
  })

  test('a container\'s fence is longer than any colon fence it holds', () => {
    const text = 'Intro.\n\n:::note\nA note.\n:::\n\nAfter.\n'
    const r = placeAnchor(text, { req: 'COV-9', slot: '1', kind: 'change', ...span(text, 'Intro.\n\n:::note') })
    assert.equal(r.text, '::::mf-change{req=COV-9 id=1}\n\nIntro.\n\n:::note\nA note.\n:::\n\n::::\n\nAfter.\n')
  })

  test('an insert in a line of text is inline, and between blocks a leaf with blank lines', () => {
    const inline = placeAnchor(PAGE, { req: 'COV-9', slot: '4', kind: 'insert', start: span(PAGE, ' and a tag').start })
    assert.deepEqual([inline.form, inline.anchored], ['inline', undefined])
    assert.match(inline.text, /^Each release has \*ship notes\*:mf-insert\{req=COV-9 id=4\} and a tag\.$/m)

    const text = 'One.\n\nTwo.\n'
    const between = placeAnchor(text, { req: 'COV-9', slot: '5', kind: 'insert', start: 5 })
    assert.deepEqual([between.form, between.text], ['leaf', 'One.\n\n::mf-insert{req=COV-9 id=5}\n\nTwo.\n'])
    assert.equal(placeAnchor(text, { req: 'COV-9', slot: '5', kind: 'insert', start: text.length }).text, 'One.\n\nTwo.\n\n::mf-insert{req=COV-9 id=5}\n')
    assert.equal(placeAnchor('', { req: 'COV-9', slot: '5', kind: 'insert', start: 0 }).text, '::mf-insert{req=COV-9 id=5}')
  })

  test('refuses a span in front matter, a table, or code', () => {
    const place = (part, kind = 'change') => () => placeAnchor(PAGE, { req: 'COV-9', slot: '1', kind, ...span(PAGE, part) })
    refuses(place('A page'), /front matter/)
    refuses(place('| c'), /in a table/)
    refuses(place('release\n```'), /in code/)
    refuses(place('ship` to'), /in code/)
    refuses(() => placeAnchor(PAGE, { req: 'COV-9', slot: '1', kind: 'insert', start: span(PAGE, 'just ship').start + 2 }), /in code/)
  })

  test('refuses a span across part of an anchor, or inside or around one, another request\'s or its own', () => {
    const text = 'Keep :mf-change[this text]{req=COV-1 id=1} and :mf-change[that]{req=COV-9 id=1} here.\n'
    const place = (start, end, kind = 'change') => () => placeAnchor(text, { req: 'COV-9', slot: '2', kind, start, end })
    const { start: s1, end: e1 } = span(text, 'this text')
    refuses(place(s1 + 1, e1 - 1), /inside COV-1's anchor for slot 1: write it in that slot's text, after COV-1/)
    refuses(place(s1 + 1, s1 + 1, 'insert'), /inside COV-1's anchor/)
    refuses(place(0, s1 + 2), /across part of COV-1's anchor/)
    refuses(place(0, span(text, ' and').start), /around COV-1's anchor for slot 1/)
    const { start: s2 } = span(text, 'that')
    refuses(place(s2, s2 + 2), /inside COV-9's own anchor for slot 1$/)
    refuses(place(span(text, ' and').end, text.indexOf(' here')), /around COV-9's own anchor/)
    refuses(() => placeAnchor(text, { req: 'COV-9', slot: '1', kind: 'change', start: 0, end: 4 }), /already has an anchor for slot 1/)

    const block = 'One.\n\n:::mf-delete{req=COV-1 id=2}\nGone.\n:::\n\nTwo.\n'
    refuses(() => placeAnchor(block, { req: 'COV-9', slot: '1', kind: 'change', start: 0, end: block.length }), /around COV-1's anchor for slot 2/)
    refuses(() => placeAnchor(block, { req: 'COV-9', slot: '1', kind: 'delete', ...span(block, 'One.\n\n:::mf') }), /across part of COV-1's anchor for slot 2/)
  })

  test('refuses an empty span, a kind it doesn\'t know, and text the format can\'t enclose', () => {
    refuses(() => placeAnchor('Text.\n', { req: 'A', slot: '1', kind: 'change', start: 1, end: 1 }), /needs text to enclose/)
    refuses(() => placeAnchor('Text.\n', { req: 'A', slot: '1', kind: 'move', start: 0, end: 1 }), /kind must be/)
    refuses(() => placeAnchor('Text.\n', { req: 'A', slot: '1', kind: 'change', start: 0, end: 99 }), /isn't in the text/)
    refuses(() => placeAnchor('a ] b\n', { req: 'A', slot: '1', kind: 'change', start: 0, end: 5 }), /can't hold an anchor/)
    refuses(() => placeAnchor('- a\n- b\n', { req: 'A', slot: '1', kind: 'insert', start: 4 }), /line of text, or between/)
  })

  test('refuses an insert inside inline markup, but not inside the text it marks up', () => {
    const inside = [
      ['see [a](http://x.com) ok', 12], ['**bold** x', 1], ['a <http://x.com> b', 7], ['a <span class="x">b</span>', 8],
      ['a &amp; b', 4], ['[foo][bar] x\n\n[bar]: http://x\n', 7], ['a \\* b', 3]
    ]
    for (const [text, start] of inside) {
      refuses(() => placeAnchor(text, { req: 'A', slot: '1', kind: 'insert', start }), /inside markup/)
    }
    assert.equal(placeAnchor('**bold** x', { req: 'A', slot: '1', kind: 'insert', start: 4 }).text, '**bo:mf-insert{req=A id=1}ld** x')
    assert.equal(placeAnchor('[a](http://x.com)', { req: 'A', slot: '1', kind: 'insert', start: 2 }).text, '[a:mf-insert{req=A id=1}](http://x.com)')
  })

  test('refuses an insert right after a :, which would make it ::mf-insert, no directive', () => {
    for (const [text, start] of [['a: b', 2], ['Note:', 5]]) {
      refuses(() => placeAnchor(text, { req: 'A', slot: '1', kind: 'insert', start }), /right after a :.*not a directive/)
    }
    assert.equal(placeAnchor('a: b', { req: 'A', slot: '1', kind: 'insert', start: 3 }).text, 'a: :mf-insert{req=A id=1}b')
    for (const [text, start] of [['see [a](http://x.com) ok', 13], ['<http://x.com>', 6], ['<span title="a:b">x</span>', 15]]) {
      refuses(() => placeAnchor(text, { req: 'A', slot: '1', kind: 'insert', start }), /inside markup/)
    }
  })

  test('quotes a req or slot that needs it, with & and " as character references', () => {
    const placed = placeAnchor('Text.\n', { req: 'A "&" B', slot: 'x y', kind: 'change', start: 0, end: 4 })
    assert.equal(placed.text, ':mf-change[Text]{req="A &quot;&amp;&quot; B" id="x y"}.\n')
    assert.deepEqual(findAnchors(placed.text).anchors.map((a) => [a.req, a.id]), [['A "&" B', 'x y']])
  })

  test('what it places, with writeRequest\'s slots, has no format error and nothing stale', () => {
    let page = PAGE
    const slots = {}
    const place = (slot, kind, where, text) => {
      const r = placeAnchor(page, { req: 'COV-9', slot, kind, ...where })
      page = r.text
      slots[slot] = { ...(r.anchored && { anchored: r.anchored }), ...(text !== undefined && { text }) }
    }
    place('1', 'change', span(PAGE, 'ship notes'), 'release notes')
    place('2', 'insert', { start: span(page, ' to ship').start }, ' now')
    place('3', 'delete', span(page, 'Two items'))
    place('4', 'insert', { start: span(page, '| a').start - 1 }, 'A table:\n')
    place('5', 'change', span(page, 'Releases'), 'Ships')
    const other = placeAnchor('One.\n\n:::note\nTwo.\n:::\n', { req: 'COV-9', slot: '6', kind: 'change', start: 0, end: 12 })
    slots[6] = { anchored: other.anchored, text: 'Both.\n' }
    const r = roundTrip(request('COV-9', slots))
    assert.deepEqual(findings({ 'help/releases.md': page, 'help/other.md': other.text }, r), [])

    // A later request's anchor goes in COV-9's slot text, after COV-9.
    const placed = placeAnchor(r.slots.get('1').text, { req: 'COV-10', slot: nextSlot(request('COV-10')), kind: 'change', start: 0, end: 7 })
    r.slots.get('1').text = placed.text
    const later = roundTrip(request('COV-10', { 1: { anchored: placed.anchored, text: 'shipping' } }, { after: ['COV-9'] }))
    assert.deepEqual(findings({ 'help/releases.md': page, 'help/other.md': other.text }, roundTrip(r), later), [])
  })
})

describe('dropAnchor', () => {
  test('undoes placeAnchor: a change or delete keeps what it encloses, and an insert goes', () => {
    const cases = [
      [PAGE, 'change', span(PAGE, 'and a tag')],
      [PAGE, 'change', { start: span(PAGE, 'Each').start, end: span(PAGE, 'One').end }],
      [PAGE, 'delete', span(PAGE, 'Run')],
      [PAGE, 'delete', span(PAGE, 'One item')],
      [PAGE, 'insert', { start: span(PAGE, ' and a tag').start }],
      ['One.\n\nTwo.\n', 'insert', { start: 5 }],
      ['One.\n\nTwo.\n', 'insert', { start: 11 }],
      ['One.\n\nTwo.', 'change', { start: 6, end: 10 }],
      ['One.\n\nTwo.', 'delete', { start: 0, end: 10 }],
      ['A.\n\n\nB.\n', 'insert', { start: 4 }],
      ['\n\nOne.\n', 'insert', { start: 0 }],
      ['A.\n\n  \nB.\n', 'delete', { start: 7, end: 9 }],
      ['A.\r\n\r\nB.\r\n\r\nC.\r\n', 'delete', { start: 6, end: 8 }],
      ['A.\r\n\r\nB.\r\n', 'insert', { start: 4 }],
      ['A.\r\n\r\nB.\r\n', 'change', { start: 0, end: 8 }]
    ]
    for (const [text, kind, where] of cases) {
      const placed = placeAnchor(text, { req: 'COV-9', slot: '1', kind, ...where })
      assert.equal(dropAnchor(placed.text, 'COV-9', '1'), text, `${kind} at ${JSON.stringify(where)}`)
    }
  })

  test('keeps a blank line placeAnchor added where the page had none', () => {
    const placed = placeAnchor('# H\nPara.\n', { req: 'A', slot: '1', kind: 'delete', start: 4, end: 9 })
    assert.equal(placed.text, '# H\n\n:::mf-delete{req=A id=1}\n\nPara.\n\n:::\n')
    assert.equal(dropAnchor(placed.text, 'A', '1'), '# H\n\nPara.\n')
  })

  test('gives back the blank lines that ended the text, but for one alone', () => {
    for (const [text, start, want = text] of [['One.\n\n\n', 5], ['\n', 1], ['One.\n', 5], ['One.', 4], ['A.\n\n', 4, 'A.\n']]) {
      const placed = placeAnchor(text, { req: 'A', slot: '1', kind: 'insert', start })
      assert.equal(dropAnchor(placed.text, 'A', '1'), want, JSON.stringify(text))
    }
  })

  test('keeps \\r\\n line endings', () => {
    const text = 'A.\r\n\r\nB.\r\n'
    assert.doesNotMatch(placeAnchor(text, { req: 'A', slot: '1', kind: 'delete', start: 6, end: 8 }).text, /[^\r]\n/)
    assert.doesNotMatch(placeAnchor(text, { req: 'A', slot: '1', kind: 'insert', start: 4 }).text, /[^\r]\n/)
    for (const t of [text, 'A.\r\n\r\nB.']) {
      const placed = placeAnchor(t, { req: 'A', slot: '1', kind: 'delete', start: 6, end: 8 })
      assert.equal(dropAnchor(placed.text, 'A', '1'), t)
    }
  })

  test('strips only the markup of a block anchor that shares its lines', () => {
    const text = '> :::mf-delete{req=A id=1}\n> Gone.\n> :::\n'
    assert.equal(dropAnchor(text, 'A', '1'), '> Gone.\n')
    assert.deepEqual(findAnchors(dropAnchor(text, 'A', '1')).anchors, [])
  })

  test('refuses an anchor that isn\'t there', () => {
    refuses(() => dropAnchor('Text.\n', 'A', '1'), /no anchor of A for slot 1/)
  })
})

describe('reanchor', () => {
  test('is the hash of what the anchor encloses now', () => {
    const placed = placeAnchor(PAGE, { req: 'COV-9', slot: '1', kind: 'change', ...span(PAGE, 'and a tag') })
    const edited = placed.text.replace('and a tag', 'and a\n  signed tag')
    const r = request('COV-9', { 1: { anchored: placed.anchored, text: 'x' } })
    assert.deepEqual(findings({ 'p.md': edited }, r), [['decision', 'stale', 'COV-9', '1']])
    r.slots.get('1').anchored = reanchor(edited, 'COV-9', '1')
    assert.equal(r.slots.get('1').anchored, hash('and a signed tag'))
    assert.deepEqual(findings({ 'p.md': edited }, r), [])
  })

  test('refuses an insert, or an anchor that isn\'t there', () => {
    refuses(() => reanchor('A :mf-insert{req=A id=1} b\n', 'A', '1'), /an insert has no hash/)
    refuses(() => reanchor('Text.\n', 'A', 1), /no anchor of A for slot 1/)
  })
})
