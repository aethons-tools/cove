// fixture makes a repository like cove's: a bare origin whose main branch
// holds two small books in metafore/books/ and a request, COV-1, in
// metafore/requests/, and a clone of it, the root the whiteboard runs in.
// Options name other files on main, and a specboard.yml.
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'

process.env.GIT_AUTHOR_NAME = process.env.GIT_COMMITTER_NAME = 'test'
process.env.GIT_AUTHOR_EMAIL = process.env.GIT_COMMITTER_EMAIL = 'test@example.com'
process.env.GIT_CONFIG_NOSYSTEM = '1'
process.env.GIT_CONFIG_GLOBAL = '/dev/null'

export const git = (cwd, ...args) => execFileSync('git', args, { cwd, encoding: 'utf8' }).trim()

// hash is a request's hash of text (metafore-requests.md, "The hash").
export const hash = (text) => `sha256:${createHash('sha256').update(text.replace(/\s+/g, ' ').trim()).digest('hex')}`

const ARCH = 'metafore/books/architecture'

// FILES: the architecture book (a book.yml, two areas with a nav.md each,
// images and attachments beside the pages, an excluded folder) and the
// manual, and COV-1, which changes a line of manual.md.
export const FILES = {
  [`${ARCH}/book.yml`]: 'name: architecture\ntitle: Architecture\nnav: [nav.md, usage/nav.md]\nexclude: [superpowers]\n',
  [`${ARCH}/nav.md`]: '- [](INDEX.md)\n  - [The manual](manual.md)\n    - [](manual-diagrams.md)\n- Decisions\n  - [](decisions/0001.md)\n',
  [`${ARCH}/usage/nav.md`]: '* Usage\n  * [Serving](serve.md)\n',
  [`${ARCH}/INDEX.md`]: '---\nsummary: The map.\n---\n# Index\n\nSee [](manual.md), [the steps](manual.md#steps), [gone](gone.md) and [nowhere](manual.md#nowhere).\n\n![A picture](images/pic.png)\n',
  [`${ARCH}/manual.md`]: '---\nsummary: The manual.\n---\n# Manual\n\n## Steps\n\nFirst :mf-change[one]{req=COV-1 id=1} step.\n',
  [`${ARCH}/manual-diagrams.md`]: '---\n---\n# Diagrams\n\n```mermaid alt="A to B"\ngraph LR; A-->B\n```\n',
  [`${ARCH}/decisions/0001.md`]: '---\n---\n# ADR 1\n',
  [`${ARCH}/usage/serve.md`]: '---\n---\n# Serve `jam`\n',
  [`${ARCH}/orphan.md`]: '---\n---\nNo title here.\n',
  [`${ARCH}/images/pic.png`]: 'png\n',
  [`${ARCH}/attachments/proto.html`]: '<p>proto</p>\n',
  [`${ARCH}/usage/attachments/serve.html`]: '<p>serve</p>\n',
  [`${ARCH}/superpowers/plan.md`]: '# Not a page\n',
  'metafore/books/help/book.yml': 'name: jam\ntitle: Jam manual\nnav: [nav.md]\n',
  'metafore/books/help/nav.md': '* [About](index.md)\n',
  'metafore/books/help/index.md': '---\nid: ROOT/index\nconventions: []\n---\n# About\n\nJam.\n',
  'metafore/requests/COV-1/request.yml': `title: One step
changelog: The manual counts its steps
slots:
  1:
    anchored: ${hash('one')}
    text: two
`,
}

export function fixture (t, { main = 'main', files = FILES, yml = null } = {}) {
  const tmp = mkdtempSync(join(tmpdir(), 'specboard-'))
  t.after(() => rmSync(tmp, { recursive: true, force: true }))
  const origin = join(tmp, 'origin.git')
  const seed = join(tmp, 'seed')
  git(tmp, 'init', '--quiet', '--bare', '-b', main, origin)
  git(tmp, 'init', '--quiet', '-b', main, seed)
  writeFileSync(join(seed, 'README'), 'cove\n')
  if (yml != null) writeFileSync(join(seed, 'specboard.yml'), yml)
  for (const [file, text] of Object.entries(files)) {
    mkdirSync(dirname(join(seed, file)), { recursive: true })
    writeFileSync(join(seed, file), text)
  }
  git(seed, 'add', '-A')
  git(seed, 'commit', '--quiet', '-m', 'main')
  git(seed, 'remote', 'add', 'origin', origin)
  git(seed, 'push', '--quiet', 'origin', main)
  const root = join(tmp, 'cove')
  git(tmp, 'clone', '--quiet', origin, root)
  return { tmp, origin, seed, root }
}
