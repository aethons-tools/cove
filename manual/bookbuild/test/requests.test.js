import assert from 'node:assert/strict'
import { describe, test } from 'node:test'
import { catalog, render } from '../index.js'
import { book, page } from './helpers.js'

// html renders a page with body as a.md in a build, and returns its HTML
// after the title, and its messages.
async function html (body, build = 'team') {
  const c = catalog(book({ 'nav.md': '* [](a.md)\n* [](b.md)\n', 'a.md': page(body), 'b.md': page('## Far\n\nB.', { title: 'B' }) }))
  const r = await render(c, 'a.md', { build })
  return { html: r.html.replace(/^<h1[^>]*>.*<\/h1>\n/, ''), messages: r.messages }
}

describe('requests.js: request anchors render as the as-is text', () => {
  // The example in the book-as-home design, §6, and the page without its anchors.
  const anchored = `:::mf-change{req=COV-1000 id=1}
* A live run on an API-key principal,
to measure cost per session and check prompt caching :mf-insert{req=COV-1001 id=4} through the broker.
:::
::mf-insert{req=COV-1000 id=2}
:::mf-delete{req=COV-1000 id=3}
* A per-role check of the tooling gap.
:::`
  // Each container's list stays a list of its own.
  const asIs = '<ul> <li>A live run on an API-key principal, to measure cost per session and check prompt caching through the broker.</li> </ul> ' +
    '<ul> <li>A per-role check of the tooling gap.</li> </ul>'

  for (const build of ['team', 'customer']) {
    test(`the design's example, in the ${build} build`, async () => {
      const got = await html(anchored, build)
      assert.deepEqual(got.messages, [])
      assert.doesNotMatch(got.html, /mf-|COV-/)
      assert.equal(got.html.replace(/\s+/g, ' '), asIs)
    })
  }

  test('an inline change keeps its text, with its markup; an inline insert is dropped', async () => {
    const got = await html('Run :mf-change[the *old* [check](b.md#far)]{req=COV-7 id=1} now:mf-insert{req=COV-8 id=1}.')
    assert.deepEqual(got.messages, [])
    assert.equal(got.html, '<p>Run the <em>old</em> <a href="b.html#far">check</a> now.</p>')
  })

  test('an insert on a line of its own leaves no empty paragraph', async () => {
    const got = await html('Before.\n\n:mf-insert{req=COV-7 id=1}\n\nAfter.')
    assert.equal(got.html, '<p>Before.</p>\n<p>After.</p>')
  })

  test('a change keeps a heading and its slug, and the page\'s links are checked inside it', async () => {
    const got = await html(':::mf-change{req=COV-7 id=1}\n## Kept\n\nSee [](b.md#gone).\n:::\n\nTo [here](#kept).')
    assert.match(got.html, /<h2 id="kept">Kept<\/h2>/)
    assert.deepEqual(got.messages.map((m) => [m.line, m.message]), [[8, 'link to a section that isn\'t there: b.md#gone']])
  })

  test('another request\'s anchor inside a change, and an anchor in team-only content, are dropped too', async () => {
    const body = ':::mf-change{req=COV-7 id=1}\nOld :mf-change[text]{req=COV-8 id=2}.\n\n::mf-insert{req=COV-9 id=1}\n:::\n\n:::internal\nTeam :mf-insert{req=COV-9 id=2}text.\n:::'
    const team = await html(body)
    assert.deepEqual(team.messages, [])
    assert.equal(team.html, '<p>Old text.</p>\n<div class="internal"><p>Team text.</p></div>')
    assert.equal((await html(body, 'customer')).html, '<p>Old text.</p>')
  })

  test('an mf- directive in no form of the design is an unknown directive', async () => {
    const got = await html('::mf-delete{req=COV-7 id=1}\n\nA :mf-delete[phrase]{req=COV-7 id=2}.')
    assert.deepEqual(got.messages.map((m) => m.message), [
      'unknown directive: ::mf-delete{req=COV-7 id=1}',
      'unknown directive: :mf-delete[phrase]{req=COV-7 id=2}'
    ])
  })
})
