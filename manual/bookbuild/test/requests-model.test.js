import assert from 'node:assert/strict'
import crypto from 'node:crypto'
import { describe, test } from 'node:test'
import { fileURLToPath } from 'node:url'
import { book } from './helpers.js'
import { analyze, findAnchors, hash, model, pageHash, parseRequest, strip } from '../requests/model.js'

const FIXTURE = fileURLToPath(new URL('fixture-requests', import.meta.url))
const sha = (s) => `sha256:${crypto.createHash('sha256').update(s).digest('hex')}`

// The example in the book-as-home design, §6.
const EXAMPLE = `:::mf-change{req=COV-1000 id=1}
* A live run on an API-key principal,
to measure cost per session and check prompt caching :mf-insert{req=COV-1001 id=4} through the broker.
:::
::mf-insert{req=COV-1000 id=2}
:::mf-delete{req=COV-1000 id=3}
* A per-role check of the tooling gap.
:::
`

// request returns an in-memory request with slots ({id: {anchored?, text?}}).
const request = (id, slots = {}, fields = {}) => ({
  id, title: id, changelog: id, standing: false, after: [], removes: new Map(), files: [], ...fields, slots: new Map(Object.entries(slots))
})
// run analyzes pages ({path: text}) and requests, and returns its problems as
// [code, req, slot] and its states.
function run (pages, ...requests) {
  const r = analyze({ pages: new Map(Object.entries(pages)), requests: new Map(requests.map((q) => [q.id, q])) })
  return { codes: r.problems.map((p) => [p.code, p.req, p.slot]), states: r.states, result: r }
}

describe('findAnchors', () => {
  test('finds the design\'s example, with offsets, what each encloses, and nesting', () => {
    const { anchors, problems } = findAnchors(EXAMPLE)
    assert.deepEqual(problems, [])
    assert.deepEqual(anchors.map((a) => [a.req, a.id, a.kind, a.form, a.line, a.within]), [
      ['COV-1000', '1', 'change', 'container', 1, []],
      ['COV-1001', '4', 'insert', 'inline', 3, [0]],
      ['COV-1000', '2', 'insert', 'leaf', 5, []],
      ['COV-1000', '3', 'delete', 'container', 6, []]
    ])
    const [change, insert, leaf, del] = anchors
    assert.equal(EXAMPLE.slice(change.start, change.end), EXAMPLE.split('\n').slice(0, 4).join('\n'))
    assert.match(EXAMPLE.slice(change.inner.start, change.inner.end), /^\* A live run.*the broker\.$/s)
    assert.equal(EXAMPLE.slice(insert.start, insert.end), ':mf-insert{req=COV-1001 id=4}')
    assert.equal(insert.inner, null)
    assert.equal(EXAMPLE.slice(leaf.start, leaf.end), '::mf-insert{req=COV-1000 id=2}')
    assert.equal(EXAMPLE.slice(del.inner.start, del.inner.end), '* A per-role check of the tooling gap.')
  })

  test('an inline change encloses its label, markup and all', () => {
    const text = 'Run :mf-change[the *old* check]{req=COV-7 id=1} now.'
    const [a] = findAnchors(text).anchors
    assert.equal(text.slice(a.inner.start, a.inner.end), 'the *old* check')
  })

  test('a container inside a list item has offsets in the page', () => {
    const text = '* Item\n\n  :::mf-delete{req=COV-7 id=1}\n  Gone.\n  :::\n'
    const [a] = findAnchors(text).anchors
    assert.equal(text.slice(a.inner.start, a.inner.end), 'Gone.')
    assert.equal(a.line, 3)
  })

  test('a container anchor whose closing fence closes the container around it is unclosed', () => {
    const text = ':::internal\nNote.\n\n:::mf-change{req=COV-7 id=1}\nOld.\n:::\n:::\n'
    const { anchors, problems } = findAnchors(text)
    assert.equal(anchors.length, 1)
    assert.deepEqual(problems.map((p) => [p.code, p.req, p.slot, p.line]), [['unclosed-anchor', 'COV-7', '1', 4]])
    assert.match(problems[0].message, /no closing fence of its own: give the container around it a longer fence/)
    assert.deepEqual(findAnchors(text.replace(/^:::internal/, '::::internal').replace(/:::\n$/, '::::\n')).problems, [])
    assert.deepEqual(findAnchors('> :::mf-change{req=COV-7 id=1}\n> Old.\n> :::\n').problems, [])
  })

  test('a blockquoted child\'s closing fence isn\'t the anchor\'s own', () => {
    const text = ':::internal\n:::mf-change{req=COV-7 id=1}\nOld.\n\n> :::tip\n> x\n> :::\n:::\n'
    assert.deepEqual(findAnchors(text).problems.map((p) => [p.code, p.line]), [['unclosed-anchor', 2]])
    assert.deepEqual(findAnchors('> > :::mf-change{req=COV-7 id=1}\n> > Old.\n> > :::\n').problems, [])
  })

  test('a fence that isn\'t the anchor\'s own, nested in a list or indented 4 columns, leaves it unclosed', () => {
    for (const text of [
      ':::internal\nNote.\n\n:::mf-change{req=COV-7 id=1}\nOld.\n\n- - ::::tip\n    x\n    ::::\n:::\n:::\n',
      ':::internal\nNote.\n\n:::mf-change{req=COV-7 id=1}\nOld.\n\n10. :::tip\n    x\n    :::\n:::\n:::\n',
      ':::internal\nNote.\n\n:::mf-change{req=COV-7 id=1}\nOld.\n    :::\n:::\n',
      ':::mf-change{req=COV-7 id=1}\nOld.\n\t:::\n'
    ]) assert.deepEqual(findAnchors(text).problems.map((p) => p.code), ['unclosed-anchor'], text)
    assert.deepEqual(findAnchors(':::mf-change{req=COV-7 id=1}\nOld.\n\n- ::::tip\n  x\n  ::::\n:::\n').problems, [])
    assert.deepEqual(findAnchors('* Item\n\n  :::mf-delete[label]{req=COV-7 id=1}\n  :::\n').problems, [])
  })

  test('a container anchor left open at the end of the text is unclosed', () => {
    for (const text of [':::mf-change{req=COV-7 id=1}\nOld.\n', ':::mf-delete{req=COV-7 id=1}\n', ':::mf-change{req=COV-7 id=1}\nOld.\n\t:::\n']) {
      const { problems } = findAnchors(text)
      assert.deepEqual(problems.map((p) => p.code), ['unclosed-anchor'], text)
      assert.match(problems[0].message, /no closing fence of its own: end it with one, such as :::$/, text)
    }
  })

  test('a container anchor that took the closing fence of the container directive it ends with is unclosed', () => {
    const text = '::::internal\n:::mf-change{req=R id=1}\n:::tip\nx\n:::\n:::\n::::\n'
    const { problems } = findAnchors(text)
    assert.deepEqual(problems.map((p) => [p.code, p.req, p.slot, p.line]), [['unclosed-anchor', 'R', '1', 2]])
    assert.match(problems[0].message, /took the closing fence of the :::tip it ends with/)
    assert.deepEqual(findAnchors(':::::internal\n::::mf-change{req=R id=1}\n:::tip\nx\n:::\n::::\n:::::\n').problems, [])
  })

  test('no anchor in code, and mf- directives that aren\'t anchors are problems', () => {
    const { anchors, problems } = findAnchors('`:mf-insert{req=A id=1}`\n\n```\n::mf-insert{req=A id=2}\n```\n\n::mf-change{req=A id=3}\n\n:mf-insert{req=A}\n\n:mf-other{req=A id=4}\n')
    assert.deepEqual(anchors, [])
    assert.deepEqual(problems.map((p) => [p.code, p.line, p.message]), [
      ['bad-anchor', 7, 'mf-change can\'t be written as a leaf directive'],
      ['bad-anchor', 9, 'mf-insert needs a req and an id'],
      ['bad-anchor', 11, 'mf-other can\'t be written as an inline directive']
    ])
  })
})

describe('the hash', () => {
  test('is over the enclosed text with other anchors stripped and whitespace collapsed', () => {
    const { anchors } = findAnchors(EXAMPLE)
    const [change] = anchors
    const stripped = strip(EXAMPLE, anchors, change.inner.start, change.inner.end)
    assert.equal(stripped, '* A live run on an API-key principal,\nto measure cost per session and check prompt caching  through the broker.')
    assert.equal(hash(stripped), sha('* A live run on an API-key principal, to measure cost per session and check prompt caching through the broker.'))
  })

  test('a change\'s markup goes and its text stays; whitespace changes don\'t change the hash', () => {
    assert.equal(strip('A :mf-change[b *c*]{req=X id=1} d :mf-insert{req=Y id=1}.'), 'A b *c* d .')
    assert.equal(strip(EXAMPLE).replace(/\s+/g, ' ').trim(),
      '* A live run on an API-key principal, to measure cost per session and check prompt caching through the broker. * A per-role check of the tooling gap.')
    assert.equal(pageHash('One  two\nthree\n'), pageHash('  One two\n\n  three'))
    assert.notEqual(pageHash('One two three'), pageHash('One two four'))
  })
})

describe('parseRequest', () => {
  test('reads the design\'s request.yml', () => {
    const h = sha('x')
    const { request, problems } = parseRequest('COV-1000', `title: Improve ADR 0001
changelog: Updated the prerequisites for ADR 0001
standing: false
after: []
removes:
  architecture/decisions/0002-old.md: ${h}
slots:
  1:
    anchored: ${h}
    text: |
      * A live run.
  2:
    text: |
      * Check the API status history for the past 90 days.
  3:
    anchored: ${h}
`)
    assert.deepEqual(problems, [])
    assert.equal(request.title, 'Improve ADR 0001')
    assert.equal(request.standing, false)
    assert.deepEqual([...request.removes], [['architecture/decisions/0002-old.md', h]])
    assert.deepEqual([...request.slots], [
      ['1', { anchored: h, text: '* A live run.\n' }],
      ['2', { anchored: undefined, text: '* Check the API status history for the past 90 days.\n' }],
      ['3', { anchored: h, text: undefined }]
    ])
  })

  test('reports each field that is wrong', () => {
    const { problems } = parseRequest('X-1', `title: ""
standing: yes
after: [X-1]
removes:
  a.md: md5:00
slots:
  1: {}
  2: {anchored: sha256:00, text: 3, note: x}
color: red
`)
    assert.deepEqual(problems.map((p) => p.message), [
      'request.yml: unknown field "color"',
      'request.yml: title must be text',
      'request.yml: changelog must be text',
      'request.yml: standing must be true or false',
      'request.yml: after can\'t name the request itself',
      'request.yml: removes: a.md needs a sha256: hash',
      'request.yml: slot 1 has neither anchored nor text',
      'request.yml: slot 2: unknown field "note"',
      'request.yml: slot 2: anchored must be a sha256: hash',
      'request.yml: slot 2: text must be text'
    ])
  })

  test('a duplicate key, or YAML that isn\'t a mapping, has no request', () => {
    const dup = parseRequest('X-1', 'title: a\ntitle: b\n')
    assert.equal(dup.request, undefined)
    assert.match(dup.problems[0].message, /^request.yml: isn't valid YAML: Map keys must be unique/)
    assert.deepEqual(parseRequest('X-1', '- a\n').problems.map((p) => p.message), ['request.yml: isn\'t a mapping of fields'])
  })

  test('slot keys 1 and "1" are a duplicate key, though the parser takes them as two', () => {
    const dup = parseRequest('X-1', 'title: T\nchangelog: C\nslots:\n  1: {text: a}\n  "1": {text: b}\n')
    assert.equal(dup.request, undefined)
    assert.deepEqual(dup.problems.map((p) => p.message), ['request.yml: duplicate key "1"'])
  })

  test('a hash that isn\'t a string, a removes or slots that isn\'t a mapping, and a changelog of two lines are wrong', () => {
    const h = sha('x')
    const { problems } = parseRequest('X-1', `title: T\nchangelog: |\n  One.\n  Two.\nremoves: {a.md: [${h}]}\nslots:\n  1: {anchored: [${h}]}\n`)
    assert.deepEqual(problems.map((p) => p.message), [
      'request.yml: changelog must be one line',
      'request.yml: removes: a.md needs a sha256: hash',
      'request.yml: slot 1: anchored must be a sha256: hash'
    ])
    assert.deepEqual(parseRequest('X-1', 'title: T\nchangelog: C\nremoves: abc\nslots: abc\n').problems.map((p) => p.message), [
      'request.yml: removes must map pages to hashes',
      'request.yml: slots must map slot ids to slots'
    ])
  })
})

describe('analyze', () => {
  test('the format errors that Check fails the gate on', () => {
    const { codes, states } = run({
      'a.md': ':mf-insert{req=GONE-1 id=1} :mf-insert{req=X-1 id=1} :mf-insert{req=X-1 id=1} :mf-insert{req=X-1 id=9}\n\n' +
        ':::mf-change{req=X-1 id=2}\nOld :mf-change[text]{req=X-1 id=3}.\n:::\n'
    }, request('X-1', { 1: { text: 'a' }, 2: { anchored: sha('x'), text: 'b' }, 3: { text: 'c' } }))
    assert.deepEqual(codes, [
      ['no-request', 'GONE-1', '1'],
      ['duplicate-slot', 'X-1', '1'],
      ['unknown-slot', 'X-1', '9'],
      ['self-nested', 'X-1', '3'],
      ['stale', 'X-1', '2'],
      ['slot-mismatch', 'X-1', '3']
    ])
    assert.equal(states.get('X-1').errors, 4)
    assert.equal(states.get('X-1').ready, false)
  })

  test('a slot\'s fields must fit its anchor', () => {
    const { result } = run({ 'a.md': ':mf-insert{req=X-1 id=1}\n\n:::mf-delete{req=X-1 id=2}\nA.\n:::\n\n:mf-change[b]{req=X-1 id=3}' },
      request('X-1', { 1: { anchored: sha('x'), text: 'a' }, 2: { anchored: sha('A.'), text: 'z' }, 3: { text: 'c' } }))
    assert.deepEqual(result.problems.map((p) => p.message), [
      'X-1\'s slot 1 is for an insert, so it can\'t have anchored',
      'X-1\'s slot 2 is for a delete, so it can\'t have text',
      'X-1\'s slot 3 is for a change, so it needs anchored'
    ])
  })

  test('an anchor in another request\'s slot text needs that request in after', () => {
    const outer = request('X-1', { 1: { text: 'New :mf-insert{req=X-2 id=1} text.' } })
    const { codes, states, result } = run({ 'a.md': ':mf-insert{req=X-1 id=1}' }, outer, request('X-2', { 1: { text: 'more' } }))
    assert.deepEqual(codes, [['not-after', 'X-2', '1']])
    assert.deepEqual(result.anchors[1].place, { req: 'X-1', slot: '1' })
    assert.deepEqual(states.get('X-2').notAfter, ['X-1'])
    assert.equal(states.get('X-1').ready, true)
    const after = run({ 'a.md': ':mf-insert{req=X-1 id=1}' }, outer, request('X-2', { 1: { text: 'more' } }, { after: ['X-1'] }))
    assert.deepEqual(after.codes, [])
    assert.deepEqual(after.states.get('X-2').blockedBy, ['X-1'])
  })

  test('an anchor in its own request\'s slot text is self-nested', () => {
    const { codes, states } = run({ 'a.md': ':mf-insert{req=X-1 id=1}' },
      request('X-1', { 1: { text: 'New :mf-insert{req=X-1 id=2}' }, 2: { text: 'more' } }))
    assert.deepEqual(codes, [['self-nested', 'X-1', '2']])
    assert.equal(states.get('X-1').ready, false)
  })

  test('a cycle in after is reported for each request on it', () => {
    const { codes, states } = run({ 'a.md': ':mf-insert{req=X-1 id=1} :mf-insert{req=X-2 id=1} :mf-insert{req=X-3 id=1}' },
      request('X-1', { 1: { text: 'a' } }, { after: ['X-2'] }),
      request('X-2', { 1: { text: 'b' } }, { after: ['X-1'] }),
      request('X-3', { 1: { text: 'c' } }, { after: ['X-1'] }))
    assert.deepEqual(codes, [['after-cycle', 'X-1', undefined], ['after-cycle', 'X-2', undefined]])
    assert.deepEqual(states.get('X-3').blockedBy, ['X-1'])
  })

  test('after names a request whose request.yml is broken: blocked', () => {
    const r = analyze({ pages: new Map([['a.md', ':mf-insert{req=X-2 id=1}']]), requests: new Map([['X-2', request('X-2', { 1: { text: 'more' } }, { after: ['X-1'] })]]), broken: new Set(['X-1']) })
    assert.deepEqual(r.states.get('X-2').blockedBy, ['X-1'])
    assert.equal(r.states.get('X-2').ready, false)
  })

  test('after names a request that is no longer open: not blocked', () => {
    const { states } = run({ 'a.md': ':mf-insert{req=X-2 id=1}' }, request('X-2', { 1: { text: 'more' } }, { after: ['X-1'] }))
    assert.deepEqual(states.get('X-2').blockedBy, [])
    assert.equal(states.get('X-2').ready, true)
  })
})

describe('model: the fixture repository', () => {
  const m = model(FIXTURE)

  test('loads its pages and requests', () => {
    assert.deepEqual([...m.pages.keys()], ['architecture/guide.md', 'architecture/old.md', 'architecture/plan.md'])
    assert.deepEqual([...m.requests.keys()], ['COV-1000', 'COV-1001', 'COV-1002', 'COV-1003', 'fixes'])
    assert.deepEqual(m.requests.get('COV-1003').files, ['architecture/new-page.md'])
    assert.equal(m.requests.get('fixes').standing, true)
    assert.deepEqual(m.requests.get('COV-1002').after, ['COV-1000'])
  })

  test('finds anchors in pages and in slot text, but not in code', () => {
    assert.deepEqual(m.anchors.map((a) => [a.req, a.id, a.place]), [
      ['COV-1003', '1', { page: 'architecture/guide.md' }],
      ['COV-1000', '1', { page: 'architecture/plan.md' }],
      ['COV-1001', '4', { page: 'architecture/plan.md' }],
      ['COV-1000', '2', { page: 'architecture/plan.md' }],
      ['COV-1000', '3', { page: 'architecture/plan.md' }],
      ['fixes', '1', { page: 'architecture/plan.md' }],
      ['COV-1002', '1', { req: 'COV-1000', slot: '1' }]
    ])
  })

  test('works out each request\'s state', () => {
    const state = (id) => {
      const { ready, conflicts, stale, blockedBy, unanchored } = m.states.get(id)
      return { ready, conflicts, stale: stale.map((s) => s.slot ?? s.page), blockedBy, unanchored }
    }
    const none = { conflicts: [], stale: [], blockedBy: [], unanchored: [] }
    // Its removes hash and its slots' match; a reflowed inline change too.
    assert.deepEqual(state('COV-1000'), { ready: true, ...none })
    assert.deepEqual(state('fixes'), { ready: true, ...none })
    // Its insert is inside COV-1000's change.
    assert.deepEqual(state('COV-1001'), { ready: false, ...none, conflicts: ['COV-1000'] })
    // Its anchor is in COV-1000's slot text, and its hash is of that text.
    assert.deepEqual(state('COV-1002'), { ready: false, ...none, blockedBy: ['COV-1000'] })
    // The guide says "twice" where its hash was taken over "once".
    assert.deepEqual(state('COV-1003'), { ready: false, ...none, stale: ['1'], unanchored: ['2'] })
    assert.deepEqual(m.problems.map((p) => [p.level, p.code, p.req, p.slot]), [
      ['decision', 'conflict', 'COV-1001', '4'],
      ['decision', 'stale', 'COV-1003', '1'],
      ['decision', 'unanchored', 'COV-1003', '2']
    ])
  })

  test('a removed page that changed, or is gone, is stale', () => {
    const r = analyze({
      pages: new Map([['a.md', 'Changed.']]),
      requests: new Map([['X-1', request('X-1', {}, { removes: new Map([['a.md', pageHash('Was.')], ['b.md', pageHash('B.')]]) })]])
    })
    assert.deepEqual(r.states.get('X-1').stale.map((s) => [s.page, s.actual]), [['a.md', pageHash('Changed.')], ['b.md', null]])
    assert.deepEqual(r.problems.map((p) => p.message), ['X-1 removes a.md, which has changed', 'X-1 removes b.md, which isn\'t there'])
  })

  test('a request directory without a readable request.yml is reported once, not at each of its anchors', () => {
    const root = book({
      'metafore/books/a/p.md': ':mf-insert{req=X-1 id=1} :mf-insert{req=X-2 id=1}',
      'metafore/requests/X-1/a/new.md': '# New',
      'metafore/requests/X-2/request.yml': 'title: [\n'
    })
    const r = model(root)
    assert.deepEqual([...r.broken], ['X-1', 'X-2'])
    assert.deepEqual(r.problems.map((p) => [p.code, p.req]), [['bad-request', 'X-1'], ['bad-request', 'X-2']])
    assert.equal(r.problems[0].message, 'metafore/requests/X-1 has no request.yml')
  })
})
