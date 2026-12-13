import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { catalog, render } from '../index.js'
import { book, FIXTURE, page } from './helpers.js'

// one renders a.md of a book of pages (with a.md's body given as `body`).
async function one (body, { front, files = {}, ...options } = {}) {
  const c = catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': page(body, { front }), ...files }))
  return render(c, 'a.md', { build: 'team', ...options })
}
const errors = (r) => r.messages.filter((m) => m.level === 'error').map((m) => m.message)
const warnings = (r) => r.messages.filter((m) => m.level === 'warning').map((m) => m.message)

describe('the fixture book', () => {
  const c = catalog(FIXTURE)
  for (const build of ['team', 'customer']) {
    test(`renders every page but the team-only ones in the ${build} build with no messages`, async () => {
      for (const path of ['index.md', 'guide.md', 'conventions/index.md']) {
        assert.deepEqual((await render(c, path, { build })).messages, [], path)
      }
    })
  }

  test('index.md, team build', async () => {
    const r = await render(c, 'index.md', { build: 'team' })
    assert.equal(r.title, 'Fixture book')
    assert.deepEqual(r.files, ['attachments/mock.html', 'images/pic.png'])
    assert.match(r.html, /<h1 id="fixture-book">Fixture book<\/h1>/)
    assert.match(r.html, /<span class="internal">this phrase<\/span>/)
    assert.match(r.html, /<div class="internal"><div class="note"><p>A team-only note\.<\/p><\/div><\/div>/)
    assert.match(r.html, /<a href="guide\.html#set-up">section of it<\/a>/)
    assert.match(r.html, /<a href="guide\.html">The guide<\/a>/)
    assert.match(r.html, /<th colspan="2">Both<\/th>/)
    assert.match(r.html, /<td>\n<ul>\n<li>a list in a cell<\/li>/)
    assert.doesNotMatch(r.html, /comment|data-place/)
  })

  test('index.md, customer build', async () => {
    const r = await render(c, 'index.md', { build: 'customer' })
    assert.doesNotMatch(r.html, /internal|this phrase|team-only/i)
    assert.match(r.html, /<div class="note"><p>A note\.<\/p><\/div>/)
  })

  test('guide.md drops its team section in the customer build, so its slug is the team build\'s only', async () => {
    assert.match((await render(c, 'guide.md', { build: 'team' })).html, /<div class="internal"><p>Only the team/)
    assert.doesNotMatch((await render(c, 'guide.md', { build: 'customer' })).html, /Only the team/)
  })

  test('a team-only area\'s page links to the book', async () => {
    const r = await render(c, 'team/runbook.md', { build: 'team' })
    assert.match(r.html, /<a href="\.\.\/guide\.html">guide<\/a>/)
    assert.deepEqual(r.messages, [])
  })
})

describe('frontmatter.js', () => {
  test('a page needs front matter', async () => {
    const c = catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': '# A page\n' }))
    const r = await render(c, 'a.md')
    assert.deepEqual(r.messages, [{ level: 'error', file: 'a.md', line: 1, message: 'the page has no front matter' }])
  })

  test('the known fields, each of its type, pass', async () => {
    const front = 'id: x/y\nconventions: []\nsummary: S.\nread_when: R.\nowns: O.\nprereqs: P.\ntier: leaf\n' +
      'updated: 2026-12-11\ninternal: false\nnormative: true\nchange: COV-508\n'
    assert.deepEqual((await one('Text.', { front })).messages, [])
  })

  test('an unknown field, or one of the wrong type, is an error on its line', async () => {
    const r = await one('Text.', { front: 'id: a\nsumary: typo\ninternal: yes\nchange: cov-1\n' })
    assert.deepEqual(r.messages.map((m) => [m.line, m.message]), [
      [3, 'unknown front matter field "sumary"'],
      [4, 'front matter field "internal" must be true or false'],
      [5, 'front matter field "change" must be an issue key, such as COV-508']
    ])
  })

  test('invalid YAML, or not a mapping, is an error', async () => {
    assert.match(errors(await one('Text.', { front: 'id: [a\n' }))[0], /isn't valid YAML/)
    assert.deepEqual(errors(await one('Text.', { front: '- a\n' })), ["the front matter isn't a mapping of fields"])
  })

  test('a convention must be a section of conventions/index.md', async () => {
    const files = { 'conventions/index.md': page('## Sentence case\n', { title: 'Conventions' }) }
    assert.deepEqual(errors(await one('Text.', { front: 'conventions: [sentence-case]\n', files })), [])
    assert.deepEqual(errors(await one('Text.', { front: 'conventions: [title-case]\n', files })),
      ['convention "title-case" isn\'t a section of conventions/index.md'])
  })
})

describe('definition lists', () => {
  test('a term, then its text on lines that start with `: `', async () => {
    const r = await one('Released\n: What the latest release does.\n\nNext\n: What `main` does.\n')
    assert.match(r.html, /<dl>\n<dt>Released<\/dt>\n<dd>What the latest release does\.\n<\/dd>\n<dt>Next<\/dt>/)
    assert.deepEqual(r.messages, [])
  })

  test('without a blank line before it, the next term joins the text, with a warning', async () => {
    const r = await one('Released\n: What the latest release does.\nNext\n: What `main` does.\n')
    assert.equal(r.html.match(/<dt>/g).length, 1)
    assert.match(r.html, /<dd>What the latest release does\.\nNext\n<\/dd>/)
    assert.deepEqual(r.messages.map((m) => [m.level, m.line]), [['warning', 7]])
  })
})

describe('internal.js', () => {
  const body = 'Kept :internal[secret phrase].\n\n:::internal\nA team block.\n:::\n\n:internal[alone]\n'
  test('the team build marks team-only content', async () => {
    const r = await one(body)
    assert.match(r.html, /<p>Kept <span class="internal">secret phrase<\/span>\.<\/p>/)
    assert.match(r.html, /<div class="internal"><p>A team block\.<\/p><\/div>/)
  })

  test('the customer build drops it, and a paragraph left empty', async () => {
    const r = await one(body, { build: 'customer' })
    assert.equal(r.html, '<h1 id="a-page">A page</h1>\n<p>Kept .</p>')
    assert.deepEqual(r.messages, [])
  })

  test('the customer build drops a list item, or a list, left empty', async () => {
    let r = await one('- Kept\n- :internal[secret]\n', { build: 'customer' })
    assert.equal(r.html, '<h1 id="a-page">A page</h1>\n<ul>\n<li>Kept</li>\n</ul>')
    r = await one('- :internal[secret]\n', { build: 'customer' })
    assert.equal(r.html, '<h1 id="a-page">A page</h1>')
  })

  test('a container inside another uses one more colon', async () => {
    const r = await one('::::internal\n:::note\nA team note.\n:::\n::::\n')
    assert.match(r.html, /<div class="internal"><div class="note"><p>A team note\.<\/p><\/div><\/div>/)
  })
})

describe('links.js', () => {
  const files = {
    'b.md': page('## Set up\n\n:::internal\n## Team only\n:::\n', { title: 'Page B' }),
    'sub/c.md': page('[up](../a.md)', { title: 'Page C' }),
    'secret.md': page('Secret.', { front: 'internal: true\n', title: 'Secret' })
  }

  test('a link to a page or a section points at its HTML', async () => {
    const r = await one('[b](b.md), [set up](b.md#set-up), [c](sub/c.md), [here](#a-page), [web](https://example.com/x.md)', { files })
    assert.match(r.html, /<a href="b\.html">b<\/a>, <a href="b\.html#set-up">set up<\/a>, <a href="sub\/c\.html">c<\/a>, <a href="#a-page">here<\/a>, <a href="https:\/\/example\.com\/x\.md">web<\/a>/)
    assert.deepEqual(r.messages, [])
  })

  test('a link with no text shows the page\'s title', async () => {
    assert.match((await one('[](b.md) and [](b.md#set-up)', { files })).html, /<a href="b\.html">Page B<\/a> and <a href="b\.html#set-up">Page B<\/a>/)
  })

  test('a link to a page or a section that isn\'t there is an error on its line', async () => {
    const r = await one('Line.\n[x](gone.md)\n[y](b.md#gone)\n[z](#gone)', { files })
    assert.deepEqual(r.messages.map((m) => [m.level, m.line, m.message]), [
      ['error', 6, "link to a page that isn't there: gone.md"],
      ['error', 7, "link to a section that isn't there: b.md#gone"],
      ['error', 8, "link to a section that isn't there: #gone"]
    ])
  })

  test('a reference link resolves as an inline one', async () => {
    const r = await one('[b][ref]\n\n[ref]: b.md#set-up', { files })
    assert.match(r.html, /<a href="b\.html#set-up">b<\/a>/)
    assert.match((await one('[][ref]\n\n[ref]: b.md', { files })).html, /<a href="b\.html">Page B<\/a>/)
  })

  test('the customer build fails a link to a team-only page or section', async () => {
    const body = '[s](secret.md) [t](b.md#team-only)'
    assert.deepEqual(errors(await one(body, { files })), [])
    assert.deepEqual(errors(await one(body, { files, build: 'customer' })), [
      'link to a team-only page: secret.md',
      "link to a section that isn't there: b.md#team-only"
    ])
  })

  test('a link out of the book, or into an excluded folder, is a warning', async () => {
    const r = await one('[x](../other.md) [y](drafts/d.md)', {
      files: { 'book.yml': 'name: t\ntitle: T\nexclude: [drafts/]\n', 'drafts/d.md': 'Draft.' }
    })
    assert.deepEqual(errors(r), [])
    assert.deepEqual(warnings(r), ['link out of the book: ../other.md', 'link out of the book: drafts/d.md'])
    assert.match(r.html, /<a href="\.\.\/other\.md">x<\/a>/)
  })
})

describe('images.js', () => {
  const files = { 'images/p.png': 'png', 'attachments/m.html': '<p>m</p>' }

  test('an image or an attachment resolves to a file the page publishes', async () => {
    const r = await one('![A picture](images/p.png) [mockup](attachments/m.html)', { files })
    assert.match(r.html, /<img src="images\/p\.png" alt="A picture"> <a href="attachments\/m\.html">mockup<\/a>/)
    assert.deepEqual(r.files, ['attachments/m.html', 'images/p.png'])
    assert.deepEqual(r.messages, [])
  })

  test('a file that isn\'t there, or an image without alt text, is an error', async () => {
    const r = await one('![](images/p.png) ![Gone](images/gone.png) [m](attachments/gone.html)', { files })
    assert.deepEqual(errors(r), [
      'an image needs its alt text',
      "image that isn't there: images/gone.png",
      "file that isn't there: attachments/gone.html"
    ])
    assert.deepEqual(r.files, ['images/p.png'])
  })

  test('the customer build publishes no file that only team-only content uses', async () => {
    const body = ':::internal\n![A picture](images/p.png)\n:::\n'
    assert.deepEqual((await one(body, { files })).files, ['images/p.png'])
    assert.deepEqual((await one(body, { files, build: 'customer' })).files, [])
  })
})

describe('blocks.js', () => {
  test('a comment is dropped', async () => {
    const r = await one('<!-- block -->\n\nText <!-- inline --> here.')
    assert.doesNotMatch(r.html, /block|inline/)
    assert.deepEqual(r.messages, [])
  })

  test('raw HTML other than a comment or a table is an error, and dropped', async () => {
    const r = await one('<div>block</div>\n\nA <b>bold</b> word.\n\n<script>alert(1)</script>')
    assert.deepEqual(errors(r), [
      'raw HTML: <div>block</div> (only a comment or a table)',
      'raw HTML: <b> (only a comment or a table)',
      'raw HTML: </b> (only a comment or a table)',
      'raw HTML: <script>alert(1)</script> (only a comment or a table)'
    ])
    assert.doesNotMatch(r.html, /<div|<b>|<script/)
  })

  test('a table may have colspan and rowspan, and no other attribute', async () => {
    assert.deepEqual(errors(await one('<table><tr><td rowspan="2">x</td></tr></table>')), [])
    const r = await one('<table style="color: red"><tr><td onclick="x()">x</td></tr></table>')
    assert.deepEqual(errors(r), ['raw HTML in a table: the attribute style on <table>',
      'raw HTML in a table: the attribute onclick on <td>'])
    assert.equal(r.html, '<h1 id="a-page">A page</h1>\n<table><tbody><tr><td>x</td></tr></tbody></table>')
  })

  test('the table check reads the HTML as a browser does', async () => {
    // A `>` in a quoted value doesn't end the tag.
    let r = await one('<table><tr><td><a href="x>" onclick="alert(1)">x</a></td></tr></table>')
    assert.deepEqual(errors(r), ['raw HTML in a table: the attribute onclick on <a>'])
    assert.doesNotMatch(r.html, /onclick/)
    // A URL's character references are decoded first.
    for (const url of ['javascript:x()', 'jav&#x61;script:x()', ' &#9;java\tscript:x()', 'data:text/html,x']) {
      r = await one(`<table><tr><td><a href="${url}">x</a></td></tr></table>`)
      assert.equal(errors(r).length, 1, url)
      assert.match(errors(r)[0], /^raw HTML in a table: a link to /)
      assert.match(r.html, /<td><a>x<\/a><\/td>/)
    }
    r = await one('<table><tr><td><a href="guide.md">a</a> <a href="https://x.test/">b</a> <a href="mailto:a@x.test">c</a></td></tr></table>')
    assert.deepEqual(errors(r), [])
    // Other tags in a table are dropped, with what is in them.
    r = await one('<table><tr><td>x<script>alert(1)</script><img src=x onerror=alert(1)></td></tr></table>')
    assert.deepEqual(errors(r), ['raw HTML in a table: <script>', 'raw HTML in a table: <img>'])
    assert.match(r.html, /<td>x<\/td>/)
  })

  test('a :::note is a note', async () => {
    assert.match((await one(':::note\nMind this.\n:::')).html, /<div class="note"><p>Mind this\.<\/p><\/div>/)
  })

  test('an unknown directive is an error, and a colon in prose stays text', async () => {
    const r = await one('Set key:value at 10:12:04, a 4.5:1 ratio, :abbr[HTML].\n\n:::warning\nCareful.\n:::')
    assert.deepEqual(errors(r), ['unknown directive: :abbr[HTML]', 'unknown directive: :::warning'])
    assert.match(r.html, /<p>Set key:value at 10:12:04, a 4\.5:1 ratio, :abbr\[HTML\]\.<\/p>\n<p>Careful\.<\/p>/)
  })

  test('change marks render as their content until changes.js marks them', async () => {
    const r = await one(':::change{id=COV-508}\nNew text.\n:::\n\n::change{id=COV-509}\n')
    assert.equal(r.html, '<h1 id="a-page">A page</h1>\n<p>New text.</p>')
    assert.deepEqual(r.messages, [])
    assert.equal(r.sites, undefined)
  })

  test('the title is the only level-1 heading', async () => {
    assert.deepEqual(errors(await one('# Another')), ["a second level-1 heading: the title is the page's only one"])
    const c = catalog(book({ 'nav.md': '* [](a.md)\n', 'a.md': '---\n---\n## Not a title\n' }))
    assert.deepEqual(errors(await render(c, 'a.md')), ['the page has no level-1 heading for its title'])
  })
})

describe('places', () => {
  test('places: true says where each block and text node comes from in the page\'s source', async () => {
    const body = 'Some *emphasis* and `code`.\n\n* An item.'
    const r = await one(body, { places: true })
    const text = page(body)
    const spans = [...r.html.matchAll(/<span data-place="p:(\d+)-(\d+)">([^<]*)<\/span>/g)]
    assert.deepEqual(spans.map((m) => m[3]), ['A page', 'Some ', 'emphasis', ' and ', 'code', '.', 'An item.'])
    for (const [, start, end, t] of spans) {
      assert.equal(text.slice(start, end), t === 'code' ? '`code`' : t)
    }
    const blocks = Object.fromEntries([...r.html.matchAll(/<(h1|p|ul|li)[^>]* data-place="p:(\d+)-(\d+)">/g)].map((m) => [m[1], text.slice(m[2], m[3])]))
    assert.deepEqual(blocks, { h1: '# A page', p: 'Some *emphasis* and `code`.', ul: '* An item.', li: '* An item.' })
    assert.match(r.html, /<h1 id="a-page" data-place="p:\d+-\d+">/)
    assert.doesNotMatch(r.html, /<(em|code)[^>]* data-place/)
  })

  test('places: true leaves the whitespace between a table\'s tags unwrapped', async () => {
    const r = await one('<table>\n<thead>\n<tr>\n<th>A</th>\n</tr>\n</thead>\n<tr>\n<td>1</td>\n</tr>\n</table>', { places: true })
    assert.deepEqual(r.messages, [])
    assert.doesNotMatch(r.html, /<\/?(table|thead|tbody|tfoot|tr)[^>]*>\s*<span data-place/, r.html)
    assert.match(r.html, /<td data-place="p:\d+-\d+"><span data-place="p:\d+-\d+">1<\/span><\/td>/)
  })

  test('without it, no data-place, and the HTML is as it was', async () => {
    const r = await one('Some *emphasis*.')
    assert.doesNotMatch(r.html, /data-place/)
    assert.equal(r.html, '<h1 id="a-page">A page</h1>\n<p>Some <em>emphasis</em>.</p>')
  })
})

test('render takes the team or the customer build only, and a page of the catalog', async () => {
  const c = catalog(FIXTURE)
  await assert.rejects(render(c, 'index.md', { build: 'preview' }), /team or customer/)
  await assert.rejects(render(c, 'gone.md'), /no page gone\.md/)
})
