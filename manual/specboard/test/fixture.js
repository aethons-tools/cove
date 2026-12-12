// fixture makes a repository like cove's: a bare origin whose goal branch
// holds two small books, and a clone of it, the root the whiteboard runs in.
// Options name other branches, other files on goal, and a specboard.yml on
// both branches.
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join } from 'node:path'

process.env.GIT_AUTHOR_NAME = process.env.GIT_COMMITTER_NAME = 'test'
process.env.GIT_AUTHOR_EMAIL = process.env.GIT_COMMITTER_EMAIL = 'test@example.com'
process.env.GIT_CONFIG_NOSYSTEM = '1'
process.env.GIT_CONFIG_GLOBAL = '/dev/null'

export const git = (cwd, ...args) => execFileSync('git', args, { cwd, encoding: 'utf8' }).trim()

export const FILES = {
  'manual/antora-playbook.yml': "asciidoc:\n  attributes:\n    internal: ''\n",
  'manual/antora.yml': 'name: jam\ntitle: Jam manual\nnav:\n- modules/ROOT/nav.adoc\n- modules/projects/nav.adoc\n',
  'manual/modules/ROOT/nav.adoc': '* xref:index.adoc[About]\n\n.Inbox\n* xref:inbox/channels.adoc[Channels]\n** xref:inbox/threads.adoc[Threads]\n* xref:inbox/boards.adoc[Boards]\n',
  'manual/modules/ROOT/pages/index.adoc': '= About\n',
  'manual/modules/ROOT/pages/inbox/channels.adoc': '= Channels\n',
  'manual/modules/ROOT/pages/inbox/threads.adoc': '= Threads\n',
  'manual/modules/ROOT/pages/inbox/boards.adoc': '= Boards\n',
  'manual/modules/ROOT/pages/orphan.adoc': '= Orphan\n',
  'manual/modules/ROOT/attachments/proto.html': '<p>proto</p>\n',
  'manual/modules/ROOT/images/shot.png': 'png\n',
  'manual/modules/projects/nav.adoc': '.Projects\n* xref:agent-context.adoc[Context]\n',
  'manual/modules/projects/pages/agent-context.adoc': '= Context\n',
  'docs/antora.yml': 'name: architecture\ntitle: Architecture\nstart_page: INDEX.adoc\nnav:\n- modules/ROOT/nav.adoc\n',
  'docs/modules/ROOT/nav.adoc': '* xref:INDEX.adoc[]\n** xref:manual.adoc[]\n** xref:changes.adoc[]\n',
  'docs/modules/ROOT/pages/INDEX.adoc': '= Index\n',
  'docs/modules/ROOT/pages/manual.adoc': '= Manual\n',
  'docs/modules/ROOT/pages/changes.adoc': '= Changes\n\n[#older]\n== An older change\n\nIt changed.\n',
}

// MIXED is a repository with one book of each kind: the manual as FILES has
// it, on Antora, and the architecture book as a Markdown book (a book.yml,
// two areas with a nav.md each, images and attachments beside the pages,
// and its Changes page, changes.md, which no nav lists).
const ADOC_MANUAL = Object.fromEntries(Object.entries(FILES).filter(([f]) => f.startsWith('manual/')))
export const MIXED = {
  ...ADOC_MANUAL,
  'docs/book.yml': 'name: architecture\ntitle: Architecture\nnav: [nav.md, usage/nav.md]\nexclude: [superpowers]\n',
  'docs/nav.md': '- [](INDEX.md)\n  - [The manual](manual.md)\n    - [](manual-diagrams.md)\n- Decisions\n  - [](decisions/0001.md)\n',
  'docs/usage/nav.md': '* Usage\n  * [Serving](serve.md)\n',
  'docs/INDEX.md': '---\nsummary: The map.\n---\n# Index\n\nSee [](manual.md), [the steps](manual.md#steps), [gone](gone.md) and [nowhere](manual.md#nowhere).\n\n![A picture](images/pic.png)\n',
  'docs/manual.md': '---\nsummary: The manual.\n---\n# Manual\n\n## Steps\n\nOne.\n',
  'docs/manual-diagrams.md': '---\n---\n# Diagrams\n\n```mermaid alt="A to B"\ngraph LR; A-->B\n```\n',
  'docs/decisions/0001.md': '---\n---\n# ADR 1\n',
  'docs/usage/serve.md': '---\n---\n# Serve `jam`\n',
  'docs/orphan.md': '---\n---\nNo title here.\n',
  'docs/changes.md': '---\n---\n# Changes\n\n## older: An older change\n\nIt changed.\n',
  'docs/images/pic.png': 'png\n',
  'docs/attachments/proto.html': '<p>proto</p>\n',
  'docs/usage/attachments/serve.html': '<p>serve</p>\n',
  'docs/superpowers/plan.md': '# Not a page\n',
}

export function fixture (t, { goal = 'goal', main = 'main', files = FILES, yml = null } = {}) {
  const tmp = mkdtempSync(join(tmpdir(), 'specboard-'))
  t.after(() => rmSync(tmp, { recursive: true, force: true }))
  const origin = join(tmp, 'origin.git')
  const seed = join(tmp, 'seed')
  git(tmp, 'init', '--quiet', '--bare', '-b', main, origin)
  git(tmp, 'init', '--quiet', '-b', main, seed)
  writeFileSync(join(seed, 'README'), 'cove\n')
  if (yml != null) writeFileSync(join(seed, 'specboard.yml'), yml)
  git(seed, 'add', '-A')
  git(seed, 'commit', '--quiet', '-m', 'main')
  git(seed, 'checkout', '--quiet', '-b', goal)
  for (const [file, text] of Object.entries(files)) {
    mkdirSync(dirname(join(seed, file)), { recursive: true })
    writeFileSync(join(seed, file), text)
  }
  git(seed, 'add', '-A')
  git(seed, 'commit', '--quiet', '-m', 'goal')
  git(seed, 'remote', 'add', 'origin', origin)
  git(seed, 'push', '--quiet', 'origin', main, goal)
  const root = join(tmp, 'cove')
  git(tmp, 'clone', '--quiet', origin, root)
  return { tmp, origin, seed, root }
}
