#!/usr/bin/env node
// adoc-to-md: convert an Antora book to a Markdown book, in place, once
// (docs/modules/ROOT/pages/book-build.adoc, "Converting from AsciiDoc"; the
// format it writes is markdown-books.adoc).
//
// Each page goes through downdoc, with a pass before it that takes out what
// downdoc would drop or get wrong, and a pass after it that puts that back as
// Markdown:
//
//   header attributes     → front matter (:page-id: → id, :page-conventions: →
//                           conventions, :page-internal: → internal, …)
//   Term:: text           → a definition list
//   ifdef::internal[]     → :::internal; [.internal] on a block or section too,
//                           and [.internal]#phrase# → :internal[phrase]
//   NOTE: / [NOTE] ====   → :::note
//   [change=X], change::X[], :page-change: → :::change{id=X}, ::change{id=X},
//                           change: X
//   [mermaid,alt="…"]     → ```mermaid alt="…"
//   // comment            → <!-- comment -->
//   xref:, <<…>>          → relative links to .md pages, each id (explicit or
//                           Asciidoctor's generated one) as its heading's slug
//   image::, attachment$  → links to the files, which move beside the pages
//
// Then the book moves: antora.yml → book.yml, each nav.adoc → nav.md, and
// modules/<area>/pages/ → <out>/<area>/ (ROOT's to <out>/), with images/ and
// attachments/ beside them. <out> is the book's own folder when its only module
// is ROOT (docs/), and <book>/book otherwise (manual/book/); --out sets it.
// Last, every mention of an old path in the repository's text files becomes
// the new one: from the root (docs/modules/…), relative to the file
// (../docs/modules/…), or a page's file name alone where only one page has it
// (serve.adoc#flags), outside the books' pages. Mentions of the retired
// docs-asciidoc.adoc point at markdown-books.adoc, and AGENTS.md's docs-audit
// flags become the Markdown book's. Files in KEEP (and --keep) are only
// reported. A test's mentions are its fixtures: its paths are rewritten all or
// none, and its page names are only reported.
//
// What it can't do it prints, one `file:line: message` each, for a person to
// finish by hand: tables that don't fit a GitHub table, ids with no heading,
// AsciiDoc constructs left as text, and mentions it couldn't rewrite.
//
// Usage: node manual/tools/adoc-to-md.js [--out DIR] [--repo-root DIR] [--keep RE]... <book>
//   <book>            the folder with the book's antora.yml
//   --out DIR         where the Markdown book goes (see above)
//   --repo-root DIR   the repository whose files' mentions it rewrites
//                     (default: the book's git top level)
//   --keep RE         files (a regular expression on the repository path)
//                     whose mentions it reports but doesn't rewrite, besides
//                     KEEP below
'use strict'

const { execFileSync } = require('node:child_process')
const fs = require('node:fs')
const path = require('node:path')
const { posix } = path
const downdoc = require('downdoc')
const GithubSlugger = require('github-slugger').default
const YAML = require('yaml')

// The retired page whose mentions point at its successor.
const RETIRED = { 'docs-asciidoc.adoc': 'markdown-books.adoc' }
// AGENTS.md's docs-audit flags for the Markdown architecture book
// (markdown-books.adoc, "Auditing the architecture book").
const AUDIT_FLAGS = "--exclude 'superpowers/*' --exclude nav.md --exclude changes.md --repo-url …"
const AUDIT_SECTION = ['Auditing a mixed tree', 'Auditing the architecture book']
// Files whose mentions are reported, never rewritten: the converters
// themselves, files shared from jam-config, installed packages, the studio
// images' payload, whose docs and docs-audit tests describe any repository's
// Antora book, not cove's, and the spec board, which reads Antora books until
// it is ported.
const KEEP = [/(^|\/)node_modules\//, /^manual\/tools\//, /^standards\//, /^\.git\//,
  /^images\/[^/]+\/image-files\//, /^internal\/assemble\/[^/]+\/image-files\//, /^internal\/harnessinstall\/payload\//,
  /^images\/jam-studio-base\/docs_audit_test\.py$/, /^manual\/specboard\//]

// Header attributes → front matter fields, in the order they are written.
const FRONT = [
  ['page-id', 'id'], ['page-conventions', 'conventions'], ['summary', 'summary'], ['read_when', 'read_when'],
  ['owns', 'owns'], ['prereqs', 'prereqs'], ['tier', 'tier'], ['updated', 'updated'],
  ['page-internal', 'internal'], ['page-normative', 'normative'], ['page-change', 'change']
]
// Header attributes the Markdown book has no use for.
const DROPPED = new Set(['page-area'])

// Characters from Unicode's private use area mark, in the text downdoc
// converts, what the pass after it turns into Markdown. downdoc's patterns
// treat them as punctuation, so they don't break its inline formatting.
const T = {
  stash: '\uE000', stashEnd: '\uE001', // \uE000<n>\uE001: stash[n], a block or a span
  link: '\uE002', linkMid: '\uE003', linkEnd: '\uE004', // \uE002text\uE003<n>\uE004: links[n]
  internal: '\uE005', internalEnd: '\uE006', // a team-only phrase
  heading: '\uE007', headingEnd: '\uE008', // \uE007<n>\uE008 ends heading n
  dd: '\uE009', // a definition's first line
  apos: '\uE00A' // an apostrophe, which downdoc would curl
}
const TOKEN = /\uE000(\d+)\uE001/g
const LINK = /\uE002([^\uE003]*)\uE003(\d+)\uE004/g

const VERBATIM = /^(-{4,}|\.{4,}|\+{4,}|\/{4,})$/
const COMPOUND = /^(={4,}|\*{4,}|_{4,}|--)$/
const ADMONITIONS = ['NOTE', 'TIP', 'IMPORTANT', 'WARNING', 'CAUTION']
// A test, or a test's data, whose mentions are its fixtures.
const TEST_FILE = /(^|\/)(test|tests|testdata)\/|[._-]test\.[\w]+$|_test\.go$/
const LIST_ITEM = /^\s*(\*+|\.+|-|\d+\.)\s/
const DIRECTIVE = /^\\?(ifn?def|ifeval|endif|include)::/
// A macro still open at the end of the text: an xref or a team-only phrase.
const UNCLOSED = /xref:[^\s[]*\[[^\]]*$|<<(?:(?!>>).)*$|\[\.internal\]#[^#]*$/s

// ---------- report ----------

function reporter () {
  const items = []
  const add = (file, line, message) => {
    if (!items.some((i) => i.file === file && i.line === line && i.message === message)) items.push({ file, line, message })
  }
  return { items, add }
}

// ---------- attribute lists ----------

// parseAttrs reads a block attribute list ("[mermaid#flow.internal,alt=…]")
// into {style, ids, roles, options, named, positional}.
function parseAttrs (body) {
  const a = { style: '', ids: [], roles: [], options: [], named: {}, positional: [] }
  const anchor = /^\[([^\],]+)(?:,\s*(.*))?\]$/.exec(body)
  if (anchor) {
    a.ids.push(anchor[1])
    return a
  }
  const parts = []
  const re = /\s*(?:([\w-]+)=)?(?:"((?:[^"\\]|\\.)*)"|'([^']*)'|([^,]*))\s*(?:,|$)/g
  let m
  while ((m = re.exec(body)) && m[0] !== '') {
    parts.push({ name: m[1], value: m[2] ?? m[3] ?? (m[4] ?? '').trim() })
    if (re.lastIndex >= body.length) break
  }
  parts.forEach((p, i) => {
    if (p.name) {
      a.named[p.name] = p.value
    } else if (i === 0) {
      for (const [, mark, value] of p.value.matchAll(/([#.%]?)([^#.%]*)/g)) {
        if (!value) continue
        if (mark === '#') a.ids.push(value)
        else if (mark === '.') a.roles.push(value)
        else if (mark === '%') a.options.push(value)
        else a.style = value
      }
    } else a.positional.push(p.value)
  })
  return a
}

// attrsLine writes an attribute list back, without what the pass took out.
function attrsLine (a) {
  const first = a.style + a.roles.map((r) => `.${r}`).join('') + a.options.map((o) => `%${o}`).join('')
  const rest = [...a.positional, ...Object.entries(a.named).map(([k, v]) => `${k}="${v}"`)]
  const body = (first ? [first, ...rest] : rest).join(',')
  return body ? `[${body}]` : ''
}

// ---------- Asciidoctor's generated ids ----------

// plainAdoc is a title's text as Asciidoctor renders it, closely enough to
// generate its id.
function plainAdoc (title) {
  return title
    .replace(/\[\[[^\]]+\]\]/g, '')
    .replace(/xref:[^[\s]*\[([^\]]*)\]/g, '$1')
    .replace(/<<[^,>]+,\s*([^>]+)>>/g, '$1')
    .replace(/\[[^\]]*\](?=[#*_`])/g, '')
    .replace(/`\+(.*?)\+`/g, '$1')
    .replace(/[`#]/g, '')
    .replace(/(^|[^\p{L}\p{N}])[*_]+|[*_]+(?=[^\p{L}\p{N}]|$)/gu, '$1')
    .replace(/'/g, '\u2019')
}

// adocId generates a section's id as Asciidoctor does, with Antora's idprefix
// and idseparator (both `_`).
function adocId (title, used) {
  let id = plainAdoc(title).toLowerCase()
    .replace(/<[^>]+>|&(?:[a-z][a-z]+\d{0,2}|#\d\d\d{0,4}|#x[\da-f][\da-f][\da-f]{0,3});|[^ \p{L}\p{M}\p{N}\p{Pc}\-.]/gu, '')
    .replace(/[ .-]+/g, '_')
    .replace(/_$/, '')
  id = `_${id}`
  if (used.has(id)) {
    let n = 2
    while (used.has(`${id}_${n}`)) n++
    id = `${id}_${n}`
  }
  used.add(id)
  return id
}

// plainMd is a Markdown heading's text as rehype-slug sees it.
function plainMd (md) {
  return md
    .replace(LINK, '$1')
    .replace(/!\[[^\]]*\]\([^)]*\)/g, '')
    .replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/:internal\[([^\]]*)\]/g, '$1')
    .replace(/<!--.*?-->/g, '')
    .replace(/`/g, '')
    .replace(/(^|[^\p{L}\p{N}\\])(\*\*|__|\*|_|~~)+|(\*\*|__|\*|_|~~)+(?=[^\p{L}\p{N}]|$)/gu, '$1')
    .replace(/\\(.)/g, '$1')
    .replace(/&lt;/g, '<').replace(/&gt;/g, '>').replace(/&amp;/g, '&')
    .trim()
}

// ---------- one page ----------

// inline converts a line of AsciiDoc prose: outside code spans, it takes out
// xrefs, images, attachments, team-only phrases, inline anchors and
// passthroughs; everywhere, it hides apostrophes from downdoc.
function inline (line, ctx, n) {
  // AsciiDoc's curved quotes, before their backticks read as code.
  line = line.replace(/"`(\S|\S.*?\S)`"/g, '\u201c$1\u201d').replace(/'`(\S|\S.*?\S)`'/g, '\u2018$1\u2019')
  const s = line.replace(CODE, (m, dbl, plus, single) => {
    let code = dbl ?? plus ?? single
    if (dbl !== undefined && /^\+.*\+$/s.test(dbl)) code = dbl.slice(1, -1)
    return ctx.put(codeSpan(code))
  })
  return inlineText(s, ctx, n).replace(/'/g, T.apos)
}

// A code span: `x`, or ``x`` when x has a backtick.
const CODE = /``(.+?)``|`\+(.+?)\+`|(?<![\p{L}\p{N}`])`([^`\s](?:[^`]*?[^`\s])?)`(?![\p{L}\p{N}`])/gu
function codeSpan (code) {
  if (!code.includes('`')) return `\`${code}\``
  return /^`|`$/.test(code) ? `\`\` ${code} \`\`` : `\`\`${code}\`\``
}

// mdText escapes text that must show as it is.
const mdText = (s) => s.replace(/[\\`*_[\]#|]/g, '\\$&').replace(/&/g, '&amp;').replace(/</g, '&lt;')

function inlineText (s, ctx, n) {
  if (!s) return s
  s = s.replace(/(^| )--( |$)/g, '$1\u2014$2')
  s = s.replace(/\[\.internal\]([#*_])(\S|\S.*?\S)\1/g, (m, mark, text) =>
    T.internal + (mark === '#' ? text : `${mark}${text}${mark}`) + T.internalEnd)
  s = s.replace(/\\?xref:([^\s[]*)\[([^\]]*)\]/g, (m, target, text) => m[0] === '\\' ? m.slice(1) : ctx.link(target, text, n))
  s = s.replace(/<<([^\s,>][^,>]*)(?:,\s*([^>]+))?>>/g, (m, target, text = '') =>
    ctx.link(/\.adoc(#|$)/.test(target) ? target : `#${target}`, text, n))
  s = s.replace(/link:\{attachmentsdir\}\/([^\s[]+)\[([^\]]*)\]/g, (m, file, text) => ctx.link(`attachment$${file}`, text, n))
  s = s.replace(/(?<!image:)image:([^\s:[][^[]*)\[([^\]]*)\]/g, (m, target, attrs) => ctx.put(ctx.image(target, attrs, n)))
  s = s.replace(/\[\[([^\]]+)\]\]/g, (m, id) => {
    ctx.noHeading(id.split(',')[0], n)
    return ''
  })
  s = s.replace(/(?<![\w+\\])\+([^\s+](?:[^+]*?[^\s+])?)\+(?![\w+])/g, (m, text) => ctx.put(mdText(text)))
  for (const [re, what] of [[/pass:\w*\[/, 'pass:[]'], [/footnote:\[/, 'a footnote'], [/\b(kbd|btn|menu):\S*\[/, 'a UI macro'],
    [/\[\.[\w-]+\]#/, 'a role on a phrase']]) {
    if (re.test(s)) ctx.report(n, `${what} left as text`)
  }
  return s
}

// blockEnd returns the index after the block that starts at lines[i]: a
// delimited block to its closing delimiter, a list across the blank lines
// between its items, or a paragraph to the next blank line.
function blockEnd (lines, i) {
  const first = lines[i]
  if (VERBATIM.test(first) || COMPOUND.test(first) || first === '|===') {
    let j = i + 1
    while (j < lines.length && lines[j] !== first) j++
    return Math.min(j + 1, lines.length)
  }
  const isList = /^\s*(\*+|\.+|-|\d+\.)\s/.test(first)
  let j = i
  while (j < lines.length) {
    if (lines[j] === '') {
      let k = j
      while (k < lines.length && lines[k] === '') k++
      if (isList && k < lines.length && /^\s*(\*+|\.+|-|\d+\.)\s|^\+$/.test(lines[k])) {
        j = k
        continue
      }
      return j
    }
    if (lines[j] === '+' && j + 1 < lines.length && (VERBATIM.test(lines[j + 1]) || COMPOUND.test(lines[j + 1]))) {
      j = blockEnd(lines, j + 1)
      continue
    }
    j++
  }
  return j
}

// convertPage converts one page's AsciiDoc. ctx: {file, report(n, message),
// link(target, text, n) → token, image(target, attrs, n) → token,
// noHeading(id, n)}. It returns {front, title, body, headings: [{line, ids,
// md}]} with link tokens left in body for resolveLinks.
function convertPage (src, ctx) {
  const lines = src.replace(/\r\n?/g, '\n').split('\n')
  const stash = []
  const put = (value) => `${T.stash}${stash.push(value) - 1}${T.stashEnd}`
  ctx = { ...ctx, put }
  const out = []
  const headings = []
  const attrs = {}
  let title = ''
  let i = 0

  // The header: the title, then its attribute entries.
  while (i < lines.length && lines[i] === '') i++
  if (/^= \S/.test(lines[i] ?? '')) {
    title = lines[i].slice(2).trim()
    i++
    while (i < lines.length && lines[i] !== '') {
      const line = lines[i]
      const m = /^:(!?)([\w-]+)(!?):(?:\s+(.*))?$/.exec(line)
      if (m) {
        let value = m[4] ?? ''
        while (/ \\$/.test(value) && i + 1 < lines.length) value = value.slice(0, -2) + ' ' + lines[++i].trim()
        if (m[1] || m[3]) delete attrs[m[2]]
        else attrs[m[2]] = { value, line: i + 1 }
      } else if (/^\/\//.test(line)) {
        out.push(put(`<!-- ${line.replace(/^\/\/\s?/, '').replace(/-->/g, '--&gt;')} -->`))
      } else {
        ctx.report(i + 1, 'header line left out (an author or revision line?)')
      }
      i++
    }
  } else {
    ctx.report(1, 'the page has no = title')
  }

  // Containers open around blocks: {kind: section|block|cond, level, end, token}.
  const stack = []
  const open = (name, attrs = '') => {
    const token = put({ open: name, attrs })
    out.push('', token, '')
    return token
  }
  const close = (c) => {
    if (c.token) out.push('', put({ close: c.token }), '')
  }
  const closeUntil = (pred) => {
    while (stack.length && pred(stack[stack.length - 1])) close(stack.pop())
  }
  const wrap = (a, at, block) => {
    // A change outside, team-only inside; each its own container.
    const made = []
    if (a.named.change) made.push({ ...block, token: open('change', `id=${a.named.change}`) })
    if (a.roles.includes('internal')) made.push({ ...block, token: open('internal') })
    stack.push(...made)
    return made.length
  }
  let pending = null // the attribute lists and title before a block
  const skip = new Set() // delimiter lines an unwrapped block drops

  for (; i <= lines.length; i++) {
    // Close the blocks that end here.
    while (stack.length && stack[stack.length - 1].kind === 'block' && stack[stack.length - 1].end <= i) close(stack.pop())
    if (i === lines.length) break
    const n = i + 1
    const line = lines[i]
    if (skip.has(i)) continue

    // Delimited verbatim blocks pass through as they are; a comment block
    // becomes a comment.
    if (VERBATIM.test(line)) {
      const end = blockEnd(lines, i)
      const body = lines.slice(i + 1, end - 1)
      if (/^\/+$/.test(line)) {
        out.push(put(['<!--', ...body.map((l) => l.replace(/-->/g, '--&gt;')), '-->'].join('\n')))
        pending = null
      } else if (pending?.a.style === 'mermaid') {
        mermaid(pending, body, n)
      } else {
        if (/^\++$/.test(line)) ctx.report(n, 'a passthrough block left as raw HTML')
        flushPending(n)
        // downdoc would run a preprocessor directive even in a listing.
        out.push(...lines.slice(i, end).map((l, k) => k > 0 && k < end - i - 1 && DIRECTIVE.test(l) ? put(l) : l))
      }
      i = end - 1
      continue
    }

    if (line === '') {
      if (pending && !pending.lines.length) pending = null
      out.push('')
      continue
    }

    // A line comment.
    if (/^\/\/(?!\/)/.test(line)) {
      out.push(put(`<!-- ${line.replace(/^\/\/\s?/, '').replace(/-->/g, '--&gt;')} -->`))
      continue
    }

    // Conditionals: only `internal` is the book's.
    let m = /^(ifdef|ifndef|ifeval)::([^[]*)\[(.*)\]$/.exec(line)
    if (m) {
      if (m[1] === 'ifdef' && m[2] === 'internal' && m[3]) {
        out.push(inline(T.internal + m[3] + T.internalEnd, ctx, n))
      } else if (m[1] === 'ifdef' && m[2] === 'internal') {
        stack.push({ kind: 'cond', token: open('internal') })
      } else {
        ctx.report(n, `${line} left out: its content is kept for both builds`)
        if (!m[3] || m[1] === 'ifeval') stack.push({ kind: 'cond' })
        else out.push(inline(m[3], ctx, n))
      }
      continue
    }
    if (/^endif::[^[]*\[\]$/.test(line)) {
      closeUntil((c) => c.kind !== 'cond')
      if (stack.length) close(stack.pop())
      else ctx.report(n, 'endif:: with no ifdef::')
      continue
    }
    if (/^include::/.test(line)) {
      ctx.report(n, 'include:: left as text')
      out.push(put(line))
      continue
    }

    // A change mark where text was removed.
    m = /^change::([^[]+)\[(.*)\]$/.exec(line)
    if (m) {
      const a = parseAttrs(m[2])
      let removed = ''
      if (a.named.removed) removed = ` removed=${ctx.removed(a.named.removed, n)}`
      out.push('', put(`::change{id=${m[1]}${removed}}`), '')
      continue
    }

    // Attribute lists and a title gather until their block.
    m = /^\[(.*)\]$/.exec(line)
    if (m && !/^\[\[.*\]\]$/.test(line) || /^\[\[[^\]]+\]\]$/.test(line)) {
      pending ??= { a: { style: '', ids: [], roles: [], options: [], named: {}, positional: [] }, lines: [], kept: [], line: n }
      const a = /^\[\[/.test(line) ? parseAttrs(line.slice(1, -1)) : parseAttrs(m[1])
      const p = pending.a
      p.ids.push(...a.ids)
      p.roles.push(...a.roles)
      Object.assign(p.named, a.named)
      if (a.style) p.style = a.style
      const rest = { ...a, ids: [], roles: a.roles.filter((r) => r !== 'internal'), named: { ...a.named } }
      delete rest.named.change
      if (a.style === 'mermaid') {
        rest.style = ''
        delete rest.named.alt
      }
      if (ADMONITIONS.includes(a.style)) rest.style = ''
      const kept = attrsLine(rest)
      if (kept) pending.kept.push(kept)
      pending.lines.push(n)
      continue
    }
    if (/^\.[^\s.]/.test(line)) {
      pending ??= { a: { style: '', ids: [], roles: [], options: [], named: {}, positional: [] }, lines: [], kept: [], line: n }
      pending.title = line
      continue
    }

    // A heading.
    m = /^(={1,6})\s+(.+?)\s*$/.exec(line)
    if (m) {
      const level = m[1].length
      let text = m[2]
      const ids = pending ? [...pending.a.ids] : []
      text = text.replace(/\s*\[\[([^\],]+)(?:,[^\]]*)?\]\]\s*$/, (_, id) => {
        ids.push(id)
        return ''
      })
      if (level === 1) ctx.report(n, 'a second level-1 heading')
      closeUntil((c) => c.kind === 'block' || (c.kind === 'section' && c.level >= level))
      if (pending) wrap(pending.a, n, { kind: 'section', level })
      if (pending?.title) ctx.report(pending.line, `block title on a heading left out: ${pending.title}`)
      const h = headings.push({ line: n, ids, adoc: text }) - 1
      out.push('=' + '='.repeat(level - 1) + ' ' + inline(text, ctx, n) + T.heading + h + T.headingEnd)
      pending = null
      continue
    }

    // A block image.
    m = /^image::([^[]+)\[(.*)\]$/.exec(line)
    if (m) {
      if (pending) startBlock(n, i + 1)
      out.push(put(ctx.image(m[1], m[2], n)))
      continue
    }

    // A definition list's term.
    m = /^(?!\/\/)(\S.*?)(:{2,4}|;;)(?:\s+(.*))?$/.exec(line)
    if (m && !/^\s*[*.-]+\s/.test(line) && (m[1].split('`').length % 2 === 1)) {
      if (m[2] !== '::') ctx.report(n, `a ${m[2]} definition list left as a :: one`)
      if (pending) startBlock(n, blockEnd(lines, i))
      if (out.length && out[out.length - 1] !== '') out.push('')
      out.push(inline(m[1], ctx, n))
      let j = i + 1
      let first = m[3]
      let told = false
      if (first === undefined) {
        if (j < lines.length && lines[j] !== '' && !/^\+$/.test(lines[j]) && !LIST_ITEM.test(lines[j])) first = lines[j++]
        else {
          ctx.report(n, 'a definition with block content: left for a person')
          told = true
          first = ''
        }
      }
      out.push(T.dd + inline(first, ctx, n))
      while (j < lines.length && lines[j] !== '' && !/^(?!\/\/)(\S.*?)(:{2,4}|;;)(\s|$)/.test(lines[j])) {
        if ((/^\+$/.test(lines[j]) || LIST_ITEM.test(lines[j])) && !told) {
          ctx.report(j + 1, 'a definition with block content: left for a person')
          told = true
        }
        out.push(inline(lines[j], ctx, j + 1))
        j++
      }
      out.push('')
      i = j - 1
      continue
    }

    // An admonition paragraph.
    m = /^([A-Z]+): (.*)$/.exec(line)
    if (m && ADMONITIONS.includes(m[1]) && !pending?.a.style) {
      const end = blockEnd(lines, i)
      if (m[1] !== 'NOTE') {
        ctx.report(n, `${m[1]}: left as text (the books have only notes)`)
        if (pending) startBlock(n, end)
        out.push(inline(line, ctx, n))
        continue
      }
      pending ??= { a: { style: '', ids: [], roles: [], options: [], named: {}, positional: [] }, lines: [], kept: [], line: n }
      pending.note = true
      startBlock(n, end)
      out.push(inline(m[2], ctx, n))
      continue
    }

    // Any other block's first line.
    if (pending) {
      if (pending.a.style === 'mermaid') {
        const end = blockEnd(lines, i)
        mermaid(pending, lines.slice(i, end), n)
        i = end - 1
        continue
      }
      if (line === '|===') tableCheck(i)
      startBlock(n, blockEnd(lines, i))
      if (skip.has(i)) continue
    } else if (line === '|===') tableCheck(i)
    // A table's lines are its cells: only their inline text converts.
    if (line === '|===') {
      const end = blockEnd(lines, i)
      for (let k = i; k < end; k++) {
        if (k > i && k < end - 1 && /\\\|/.test(lines[k].replace(CODE, ''))) {
          ctx.report(k + 1, 'an escaped | in a table cell: left for a person')
        }
        out.push(k === i || k === end - 1 ? lines[k] : inline(lines[k], ctx, k + 1))
      }
      i = end - 1
      continue
    }
    if (/^\s/.test(line) && !/^\s*(\*+|\.+|-|\d+\.)\s/.test(line)) {
      out.push(line) // a literal paragraph: downdoc indents it
    } else {
      // A macro whose text runs onto the next lines converts as one.
      let j = i
      while (UNCLOSED.test(lines.slice(i, j + 1).join('\n')) && j + 1 < lines.length && lines[j + 1] !== '') j++
      out.push(inline(lines.slice(i, j + 1).join('\n'), ctx, n))
      i = j
    }
  }
  closeUntil(() => true)

  // startBlock opens the containers that the pending attribute lists ask for,
  // around the block at lines[start…end), then writes what downdoc needs of
  // them.
  function startBlock (n, end) {
    const p = pending
    pending = null
    const start = n - 1
    const a = p.a
    if (p.note || ADMONITIONS.includes(a.style)) {
      if (a.style && a.style !== 'NOTE') ctx.report(n, `[${a.style}] left as text (the books have only notes)`)
      else a.roles.push('note')
    }
    for (const id of a.ids) ctx.noHeading(id, n)
    const block = { kind: 'block', end }
    wrap(a, n, block)
    if (a.roles.includes('note')) stack.push({ ...block, token: open('note') })
    const opened = a.named.change || a.roles.includes('internal') || a.roles.includes('note')
    // An open or example block that only carried the container goes.
    if (opened && COMPOUND.test(lines[start]) && lines[start] !== '____' && !p.kept.length) {
      skip.add(start)
      skip.add(end - 1)
    }
    if (p.title) out.push(inline(p.title, ctx, p.line))
    out.push(...p.kept)
  }

  function flushPending (n) {
    if (pending) startBlock(n, blockEnd(lines, n - 1))
  }

  function mermaid (p, body, n) {
    pending = null
    const a = p.a
    for (const id of a.ids) ctx.noHeading(id, n)
    const alt = a.named.alt ?? a.positional[1]
    if (!alt) ctx.report(n, 'a diagram with no alt text')
    const made = wrap(a, n, { kind: 'cond' })
    out.push('', put(['```mermaid' + (alt ? ` alt="${alt.replace(/"/g, '\\"')}"` : ''), ...body, '```'].join('\n')), '')
    for (let k = 0; k < made; k++) close(stack.pop())
  }

  // tableCheck reports a table that doesn't fit a GitHub table: a cell with
  // block content (an `a` style, a list, a blank line inside a row), a span, or
  // a nested table.
  function tableCheck (start) {
    const end = blockEnd(lines, start)
    const cols = pending?.a.named.cols ?? ''
    const body = lines.slice(start + 1, end - 1)
    let why = ''
    if (/(^|,)\s*\d*[<^>]?(\.[<^>])?\d*\+?a/.test(cols) || body.some((l) => /(^|\s)a\|/.test(l))) why = 'a cell with AsciiDoc content'
    else if (body.some((l) => /(^|\s)\d*\.?\d+\+\|/.test(l))) why = 'a cell that spans columns or rows'
    else if (body.some((l) => /^!===/.test(l))) why = 'a nested table'
    else if (body.some((l) => /^\s*(\*+|\.+|-)\s/.test(l))) why = 'a list in a cell'
    if (why) ctx.report(start + 1, `a table that doesn't fit a GitHub table (${why}): left for a person`)
  }

  // downdoc, then the pass after it.
  const attributes = {}
  for (const [k, v] of Object.entries(attrs)) attributes[k] = v.value
  let md = downdoc(out.join('\n'), { attributes })
  md = containers(md, stash)
  const marker = new RegExp(`${T.heading}(\\d+)${T.headingEnd}`)
  for (const l of md.split('\n')) {
    const hm = marker.exec(l)
    if (hm) headings[Number(hm[1])].md = finish(l.replace(marker, '').replace(/^\s*#+ /, ''))
  }
  md = finish(md.replace(new RegExp(marker.source, 'g'), ''))
    .replace(/\n{3,}/g, '\n\n')
    .replace(/^\n+/, '')

  // Leftovers downdoc wrote as HTML or kept as AsciiDoc.
  let fence = false
  md.split('\n').forEach((l) => {
    if (/^\s*```/.test(l)) fence = !fence
    if (fence) return
    const prose = l.replace(/`[^`]*`/g, '')
    for (const [re, what] of [[/<(dl|details|mark|a name)\b/, 'HTML'], [/\b(xref|include|ifdef|endif|ifndef):/, 'an AsciiDoc macro'],
      [/<<[^>]+>>|\[\[[^\]]+\]\]/, 'an AsciiDoc reference'], [/\{[a-z][\w-]*\}/, 'an attribute reference']]) {
      const found = re.exec(prose)
      if (!found) continue
      // Find the source line by the construct, or else by the line's text.
      const words = /[\p{L}\p{N}][\p{L}\p{N} ]{7,}/u.exec(l.replace(/<[^>]*>/g, ''))?.[0]
      let at = lines.findIndex((src) => src.includes(found[0]))
      if (at < 0 && words) at = lines.findIndex((src) => src.includes(words))
      ctx.report(at + 1 || 1, `${what} left as text: ${l.trim().slice(0, 60)}`)
    }
  })

  const front = frontMatter(attrs, ctx)
  return { front, title: title ? finish(containers(downdoc(inline(title, ctx, 1)), stash)) : '', body: md, headings }
}

// finish turns the marks downdoc left alone into Markdown.
function finish (md) {
  return md
    .replace(new RegExp(T.dd, 'g'), ': ')
    .replace(new RegExp(T.internal, 'g'), ':internal[')
    .replace(new RegExp(T.internalEnd, 'g'), ']')
    .replace(new RegExp(T.apos, 'g'), "'")
}

// containers puts the stash back, writing each container's fences with one
// more colon than the containers inside it.
function containers (md, stash) {
  const height = new Map()
  const st = []
  for (const [, k] of md.matchAll(TOKEN)) {
    const v = stash[Number(k)]
    if (v?.open) {
      st.push(Number(k))
      height.set(Number(k), 0)
    } else if (v?.close) {
      const o = st.pop()
      if (st.length) height.set(st[st.length - 1], Math.max(height.get(st[st.length - 1]), height.get(o) + 1))
    }
  }
  const tokenOf = (t) => Number(/\d+/.exec(t)[0])
  return md.replace(TOKEN, (_, k) => {
    const v = stash[Number(k)]
    if (typeof v === 'string') return v
    if (v.open) return ':'.repeat(3 + height.get(Number(k))) + v.open + (v.attrs ? `{${v.attrs}}` : '')
    return ':'.repeat(3 + height.get(tokenOf(v.close)))
  })
}

function frontMatter (attrs, ctx) {
  const front = {}
  for (const [attr, field] of FRONT) {
    if (!(attr in attrs)) continue
    let v = attrs[attr].value.replace(/`\+(.*?)\+`/g, '`$1`')
    if (field === 'conventions') v = v.split(/[,\s]+/).filter(Boolean)
    else if (field === 'internal' || field === 'normative') v = true
    front[field] = v
  }
  for (const [k, v] of Object.entries(attrs)) {
    if (!FRONT.some(([a]) => a === k) && !DROPPED.has(k)) ctx.report(v.line, `header attribute :${k}: left out`)
  }
  return front
}

function writeFront (front) {
  if (!Object.keys(front).length) return '---\n---\n'
  const lines = Object.entries(front).map(([k, v]) => {
    if (Array.isArray(v)) return `${k}: [${v.join(', ')}]`
    if (v === true) return `${k}: true`
    const s = YAML.stringify(v, { lineWidth: 0 }).trimEnd()
    return `${k}: ${s}`
  })
  return `---\n${lines.join('\n')}\n---\n`
}

// ---------- the book ----------

function walkFiles (dir, rel = '') {
  if (!fs.existsSync(dir)) return []
  const out = []
  for (const e of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = rel ? `${rel}/${e.name}` : e.name
    if (e.isDirectory()) out.push(...walkFiles(path.join(dir, e.name), p))
    else if (e.isFile()) out.push(p)
  }
  return out.sort()
}

// convertBook converts the Antora book in dir. opts: {out, repoRoot}. It
// returns the report: [{file, line, message}], with paths relative to the
// repository root.
function convertBook (dir, opts = {}) {
  const bookDir = path.resolve(dir)
  const repoRoot = path.resolve(opts.repoRoot ?? gitTop(bookDir) ?? process.cwd())
  const rel = (p) => posix.normalize(path.relative(repoRoot, p).split(path.sep).join('/'))
  const report = reporter()
  const antoraFile = path.join(bookDir, 'antora.yml')
  if (!fs.existsSync(antoraFile)) throw new Error(`${dir}: no antora.yml`)
  const antora = YAML.parse(fs.readFileSync(antoraFile, 'utf8')) ?? {}
  const modulesDir = path.join(bookDir, 'modules')
  const modules = fs.existsSync(modulesDir)
    ? fs.readdirSync(modulesDir, { withFileTypes: true }).filter((e) => e.isDirectory()).map((e) => e.name).sort()
    : []
  const outDir = path.resolve(opts.out ?? (modules.every((m) => m === 'ROOT') ? bookDir : path.join(bookDir, 'book')))
  const area = (m) => m === 'ROOT' ? '' : m
  const inArea = (m, p) => area(m) ? `${area(m)}/${p}` : p
  const B = rel(bookDir)
  const O = rel(outDir)
  const join = (...p) => posix.join(...p.filter((x) => x !== '' && x !== '.'))

  // Existing folders in the out folder stay outside the book.
  const exclude = fs.existsSync(outDir)
    ? fs.readdirSync(outDir, { withFileTypes: true })
      .filter((e) => e.isDirectory() && !(outDir === bookDir && e.name === 'modules'))
      .map((e) => e.name).sort()
    : []
  if (fs.existsSync(outDir)) {
    for (const f of walkFiles(outDir)) {
      if (f.endsWith('.md') && !exclude.some((e) => f.startsWith(`${e}/`))) {
        report.add(rel(path.join(outDir, f)), 1, 'a Markdown file already in the book\'s folder: it becomes a page')
      }
    }
  }

  // Pages, nav files, images and attachments, with their new paths.
  const pages = new Map() // `${module}:${path}` → {module, path, old, out}
  const files = [] // [old, new] (absolute)
  for (const m of modules) {
    for (const f of walkFiles(path.join(modulesDir, m))) {
      const old = path.join(modulesDir, m, f)
      if (f.startsWith('pages/') && f.endsWith('.adoc')) {
        const p = f.slice('pages/'.length)
        pages.set(`${m}:${p}`, { module: m, path: p, old, out: inArea(m, p.replace(/\.adoc$/, '.md')) })
      } else if (/^(images|attachments)\//.test(f)) {
        files.push([old, path.join(outDir, inArea(m, f))])
      } else if (f !== 'nav.adoc') {
        report.add(rel(old), 1, 'a module file the Markdown book has no place for: left where it is')
      }
    }
  }
  const pageOf = (m, p) => {
    let page = pages.get(`${m}:${p}`)
    if (!page && RETIRED[p] && pages.has(`${m}:${RETIRED[p]}`)) page = pages.get(`${m}:${RETIRED[p]}`)
    return page
  }

  // resource reads an Antora resource id from a page in module m.
  const resource = (target, m, from) => {
    const [, family = 'page', rest] = /^(?:(\w+)\$)?(.*)$/.exec(target.replace(/^[^@:]*@/, ''))
    const segs = rest.split(':')
    if (segs.length > 2) return { other: true }
    let mod = m
    let p = rest
    if (segs.length === 2) {
      ;[mod, p] = segs
      if (!modules.includes(mod)) return { other: true }
    }
    if (p.startsWith('./') && from) p = posix.join(posix.dirname(from), p)
    return { family, module: mod, path: posix.normalize(p) }
  }

  // Pass 1: each page to Markdown, its links held as tokens.
  const converted = []
  for (const page of pages.values()) {
    const file = rel(page.old)
    const links = []
    const ctx = {
      report: (n, message) => report.add(file, n, message),
      noHeading: (id, n) => {
        page.noHeading ??= new Set()
        page.noHeading.add(id)
        report.add(file, n, `the id ${id} is on no heading: links to it go to the page`)
      },
      link: (target, text, n) => `${T.link}${text}${T.linkMid}${links.push({ target, text, n }) - 1}${T.linkEnd}`,
      image: (target, attrs, n) => {
        const r = resource(target.startsWith('image$') ? target : `image$${target}`, page.module, page.path)
        const a = parseAttrs(attrs)
        let alt = a.style || a.named.alt || ''
        if (!alt) report.add(file, n, `an image with no alt text: ${target}`)
        if (r.other) {
          report.add(file, n, `an image from another book left as text: ${target}`)
          return `\`image:${target}[${attrs}]\``
        }
        const to = join(area(r.module), 'images', r.path)
        if (!alt) alt = posix.basename(r.path).replace(/\.\w+$/, '')
        const img = `![${alt}](${posix.relative(posix.dirname(page.out), to)})`
        return a.named.link ? `[${img}](${a.named.link})` : img
      },
      removed: (target, n) => {
        const r = resource(target, page.module, page.path)
        if (r.other) {
          report.add(file, n, `a removed page in another book: ${target}`)
          return target
        }
        return inArea(r.module, r.path.replace(/\.adoc$/, '.md'))
      }
    }
    const src = fs.readFileSync(page.old, 'utf8')
    const result = convertPage(src, ctx)
    page.links = links
    page.result = result
    converted.push(page)
  }

  // Each page's ids → its headings' slugs.
  for (const page of converted) {
    const slugger = new GithubSlugger()
    page.ids = new Map()
    page.titles = new Map()
    if (page.result.title) slugger.slug(plainMd(page.result.title))
    const used = new Set()
    for (const h of page.result.headings) {
      const slug = slugger.slug(plainMd(h.md ?? h.adoc))
      for (const id of h.ids) page.ids.set(id, slug)
      if (!h.ids.length) page.ids.set(adocId(h.adoc, used), slug)
      page.titles.set(slug, (h.md ?? h.adoc).replace(LINK, '$1'))
    }
  }

  // linkTo resolves an xref target from a page to a Markdown link target, and
  // the text an empty link takes.
  const linkTo = (from, target, file, n) => {
    const bad = (message) => {
      report.add(file, n, message)
      return null
    }
    let pagePart = target
    let frag = ''
    const hash = target.indexOf('#')
    if (hash >= 0) {
      pagePart = target.slice(0, hash)
      frag = target.slice(hash + 1)
    }
    let to = from
    let url = ''
    if (pagePart) {
      const r = resource(pagePart.endsWith('.adoc') || /\$/.test(pagePart) ? pagePart : `${pagePart}.adoc`, from.module, from.path)
      if (r.other) return bad(`a link to another book left as text: xref:${target}`)
      if (r.family === 'attachment') {
        return { url: posix.relative(posix.dirname(from.out), join(area(r.module), 'attachments', r.path)) }
      }
      to = pageOf(r.module, r.path)
      if (!to) return bad(`a link to a page that isn't there: xref:${target}`)
      if (RETIRED[r.path] && to.path !== r.path) frag = ''
      url = to === from ? '' : posix.relative(posix.dirname(from.out), to.out)
    }
    let text = ''
    if (frag) {
      const slug = to.ids.get(frag)
      if (slug) {
        url += `#${slug}`
        text = to.titles.get(slug) ?? ''
      } else {
        report.add(file, n, `a link to an id with no heading, ${frag}: it goes to the page`)
        if (!url) url = posix.basename(to.out)
      }
    }
    return { url: url || posix.basename(to.out), text }
  }

  // Pass 2: resolve the links and write the pages.
  const conventions = converted.find((p) => p.out === 'conventions/index.md')
  const written = []
  for (const page of converted) {
    const file = rel(page.old)
    const body = page.result.body.replace(LINK, (m, text, k) => {
      const l = page.links[Number(k)]
      const to = linkTo(page, l.target, file, l.n)
      if (!to) return `${text || l.target}<!-- xref:${l.target} -->`
      // A link whose text is its target's file name shows the new one.
      const named = /^(`?)([^`]*)\.adoc\1$/.exec(text)
      if (named && (l.target.split('#')[0].endsWith(named[2] + '.adoc'))) text = `${named[1]}${posix.basename(to.url.split('#')[0], '.md')}.md${named[1]}`
      return `[${text || to.text || ''}](${to.url})`
    })
    const title = page.result.title.replace(LINK, (m, text, k) => text)
    const front = { ...page.result.front }
    // Page names in the metadata's prose are the new files'.
    for (const k of ['summary', 'read_when', 'owns', 'prereqs']) {
      if (typeof front[k] !== 'string') continue
      front[k] = front[k].replace(/(?<![\w./-])([\w./-]+)\.adoc\b/g, (m, p) => {
        const to = pageOf(page.module, posix.join(posix.dirname(page.path), `${p}.adoc`)) ?? pageOf(page.module, posix.normalize(`${p}.adoc`))
        return to ? posix.relative(posix.dirname(page.out), to.out) : m
      })
    }
    if (front.id === page.out.replace(/\.md$/, '')) delete front.id
    // Conventions name the Conventions page's sections by their slugs.
    if (Array.isArray(front.conventions) && conventions) {
      front.conventions = front.conventions.map((c) => {
        const slug = conventions.ids.get(c)
        if (!slug) report.add(file, 1, `the convention ${c} is no section of ${conventions.out}`)
        return slug ?? c
      })
    }
    if (front.change && !/^[A-Z][A-Z0-9]*-\d+$/.test(front.change)) {
      report.add(file, 1, `:page-change: ${front.change} isn't an upper-case issue key`)
    }
    const md = `${writeFront(front)}# ${title}\n\n${body}\n`
    written.push([path.join(outDir, page.out), md])
  }

  // The nav files and book.yml.
  const navs = (antora.nav ?? []).map((n) => {
    const m = /^modules\/([^/]+)\/nav\.adoc$/.exec(n)
    if (!m) {
      report.add(rel(antoraFile), 1, `a nav file the Markdown book has no place for: ${n}`)
      return null
    }
    return { module: m[1], old: path.join(bookDir, n), out: inArea(m[1], 'nav.md') }
  }).filter(Boolean)
  for (const nav of navs) {
    if (!fs.existsSync(nav.old)) continue
    const from = { module: nav.module, path: 'nav.adoc', out: nav.out }
    written.push([path.join(outDir, nav.out), convertNav(fs.readFileSync(nav.old, 'utf8'), from, rel(nav.old), report, (target, n) => linkTo(from, target, rel(nav.old), n))])
  }
  const internalAreas = (antora.ext?.internal?.modules ?? []).map((m) => {
    if (m === 'ROOT') report.add(rel(antoraFile), 1, 'ROOT is a team-only module: mark its pages internal by hand')
    return area(m)
  }).filter(Boolean)
  if (antora.start_page && navs.length) {
    const first = fs.existsSync(navs[0].old) && /xref:([^[]+)\[/.exec(fs.readFileSync(navs[0].old, 'utf8'))
    if (!first || first[1] !== antora.start_page) report.add(rel(antoraFile), 1, `the start page ${antora.start_page} isn't the first nav entry, which is the Markdown book's start page`)
  }
  for (const k of Object.keys(antora)) {
    if (!['name', 'title', 'nav', 'ext', 'start_page', 'version'].includes(k)) report.add(rel(antoraFile), 1, `antora.yml's ${k} left out`)
  }
  const list = (xs) => `[${xs.join(', ')}]`
  written.push([path.join(outDir, 'book.yml'), [
    `name: ${antora.name}`,
    `title: ${YAML.stringify(antora.title ?? '', { lineWidth: 0 }).trimEnd()}`,
    `nav: ${list(navs.map((n) => n.out))}`,
    `internal_areas: ${list(internalAreas)}`,
    `exclude: ${list(exclude)}`,
    ''
  ].join('\n')])

  // Every old path of the book, and its new one.
  const map = new Map()
  for (const page of pages.values()) {
    const to = (RETIRED[page.path] && pages.get(`${page.module}:${RETIRED[page.path]}`)) || page
    map.set(join(B, 'modules', page.module, 'pages', page.path), { to: join(O, to.out), page: to })
  }
  for (const [m, p] of Object.entries(RETIRED).flatMap(([p]) => modules.map((m) => [m, p]))) {
    const to = pageOf(m, p)
    if (to) map.set(join(B, 'modules', m, 'pages', p), { to: join(O, to.out), page: to })
  }
  for (const nav of navs) map.set(join(B, 'modules', nav.module, 'nav.adoc'), { to: join(O, nav.out) })
  for (const [from, to] of files) map.set(rel(from), { to: rel(to) })
  map.set(join(B, 'antora.yml'), { to: join(O, 'book.yml') })
  const dirs = []
  for (const m of modules) {
    dirs.push([join(B, 'modules', m, 'pages') + '/', join(O, area(m)) + '/'])
    for (const f of ['images', 'attachments']) dirs.push([join(B, 'modules', m, f) + '/', join(O, area(m), f) + '/'])
  }
  const hasSuccessor = Object.values(RETIRED).some((p) => pages.has(`ROOT:${p}`))
  // Write the new book, move its files, and remove the old one.
  for (const [p, text] of written) {
    fs.mkdirSync(path.dirname(p), { recursive: true })
    fs.writeFileSync(p, text)
  }
  for (const [from, to] of files) {
    fs.mkdirSync(path.dirname(to), { recursive: true })
    fs.renameSync(from, to)
  }
  for (const page of converted) fs.rmSync(page.old)
  for (const nav of navs) fs.rmSync(nav.old, { force: true })
  for (const m of modules) {
    const nav = path.join(modulesDir, m, 'nav.adoc')
    if (fs.existsSync(nav)) {
      report.add(rel(nav), 1, 'a nav file antora.yml doesn\'t list: left where it is')
    }
  }
  fs.rmSync(antoraFile)
  removeEmpty(modulesDir)

  // Every mention of an old path in the repository.
  const keep = [...KEEP, ...(opts.keep ?? []).map((re) => new RegExp(re))]
  const names = new Set([...pages.values()].map((p) => posix.basename(p.path)))
  // A page's file name, or its path in its module, names it where only one page has it.
  const bare = new Map()
  const name = (k, page) => bare.set(k, [...new Set([...(bare.get(k) ?? []), page])])
  for (const page of pages.values()) {
    const to = (RETIRED[page.path] && pages.get(`${page.module}:${RETIRED[page.path]}`)) || page
    name(page.path, to)
    name(posix.basename(page.path), to)
  }
  for (const [old, now] of Object.entries(RETIRED)) {
    if (!pages.has(`ROOT:${old}`) && pages.has(`ROOT:${now}`)) name(old, pages.get(`ROOT:${now}`))
  }
  rewriteMentions(repoRoot, { B, map, dirs, report, hasSuccessor, keep, names, bare, out: O })

  return report.items
}

function removeEmpty (dir) {
  if (!fs.existsSync(dir) || !fs.statSync(dir).isDirectory()) return
  for (const e of fs.readdirSync(dir)) removeEmpty(path.join(dir, e))
  if (!fs.readdirSync(dir).length) fs.rmdirSync(dir)
}

// convertNav converts a nav.adoc: its list keeps its nesting, an xref becomes a
// link, and a .Title heads the items after it.
function convertNav (src, from, file, report, linkTo) {
  const out = []
  let shift = 0
  src.replace(/\r\n?/g, '\n').split('\n').forEach((line, i) => {
    const n = i + 1
    if (line === '' || /^\/\//.test(line)) return
    let m = /^\.(\S.*)$/.exec(line)
    if (m) {
      out.push(`* ${m[1]}`)
      shift = 1
      return
    }
    m = /^(\*+)\s+(.*)$/.exec(line)
    if (!m) {
      report.add(file, n, `a nav line left out: ${line}`)
      return
    }
    let text = m[2]
    if (/\[\.internal\]#/.test(text)) {
      report.add(file, n, 'a team-only nav entry: mark its page internal: true by hand')
      text = text.replace(/\[\.internal\]#(.*)#/, '$1')
    }
    text = text.replace(/xref:([^\s[]+)\[([^\]]*)\]/g, (_, target, t) => {
      const to = linkTo(target, n)
      return to ? `[${t}](${to.url})` : t
    }).replace(/`\+(.*?)\+`/g, '`$1`')
    out.push(`${'  '.repeat(m[1].length - 1 + shift)}* ${text}`)
  })
  return out.join('\n') + '\n'
}

// ---------- mentions across the repository ----------

function gitTop (dir) {
  try {
    return execFileSync('git', ['rev-parse', '--show-toplevel'], { cwd: dir, stdio: ['ignore', 'pipe', 'ignore'] }).toString().trim()
  } catch {
    return null
  }
}

function repoFiles (root) {
  try {
    return execFileSync('git', ['ls-files', '-z', '--cached', '--others', '--exclude-standard'],
      { cwd: root, maxBuffer: 1 << 30, stdio: ['ignore', 'pipe', 'ignore'] })
      .toString().split('\0').filter((f) => f && fs.lstatSync(path.join(root, f), { throwIfNoEntry: false })?.isFile())
  } catch {
    return walkFiles(root).filter((f) => !/(^|\/)\.git\//.test(f))
  }
}

const esc = (s) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

// rewriteMentions rewrites, in every text file of the repository, each mention
// of an old path of the book (B) to its new one.
function rewriteMentions (root, { B, map, dirs, report, hasSuccessor, keep, names: pageNames, bare, out: O }) {
  const chars = `[^\\s'"\`)\\]>,;|]`
  // A mention from the repository's root (docs/modules/…), or relative to
  // the file it is in (../../docs/modules/…).
  const mention = new RegExp(`(?<![\\w./-])(?:${esc(B)}/(?:modules(?:/${chars}*)?|antora\\.yml)|` +
    `(?:\\.\\.?/)+(?:[\\w.-]+/)*(?:modules(?:/${chars}*)?|antora\\.yml))`, 'g')
  const stray = /(?<![\w./-])modules\/[\w-]+\/(?:pages|images|attachments|nav\.adoc)/
  const all = repoFiles(root)
  // Other Antora books' files name their own modules: those are theirs.
  const others = all.filter((f) => posix.basename(f) === 'antora.yml').map((f) => posix.dirname(f))
    .filter((d) => d !== B).map((d) => d === '.' ? '' : `${d}/`)
  for (const f of all) {
    const p = path.join(root, f)
    const buf = fs.readFileSync(p)
    if (buf.includes(0)) continue
    const text = buf.toString('utf8')
    const skipped = keep.some((re) => re.test(f))
    const lines = text.split('\n')
    let changed = false
    // reportKept reports a test file's mentions, which it leaves as they are.
    const reportKept = (line, i) => {
      for (const [m] of line.matchAll(mention)) {
        if (ours(m) !== null) {
          report.add(f, i + 1, `a mention of an old path in a test file with one it couldn't rewrite: ${line.trim().slice(0, 80)}`)
          break
        }
      }
      return line
    }
    // ours reads a mention as a path from the root, or null when it isn't the book's.
    const ours = (m) => {
      if (!m.startsWith('.')) return m
      const abs = posix.normalize(posix.join(posix.dirname(f), m))
      return abs.startsWith(`${B}/`) ? abs : null
    }
    // A test file's mentions are its fixtures: it is rewritten whole or not at all.
    const fixture = TEST_FILE.test(f)
    let failed = false
    const rewrite = (line, i, dry) => {
      const n = i + 1
      const say = dry ? () => {} : report.add
      if (skipped) {
        for (const [m] of line.matchAll(mention)) {
          if (ours(m) !== null) {
            say(f, n, `a mention of an old path in a file the tool doesn't edit: ${line.trim().slice(0, 80)}`)
            break
          }
        }
        return line
      }
      const names = []
      let out = line.replace(mention, (m, offset) => {
        const abs = ours(m)
        if (abs === null) return m
        // back writes a new path from the root as the mention wrote the old one.
        const back = (to) => {
          if (abs === m) return to
          const r = posix.relative(posix.dirname(f), to) + (to.endsWith('/') ? '/' : '')
          return m.startsWith('./') && !r.startsWith('..') ? `./${r}` : r
        }
        let tail = ''
        let mm = abs
        while (/[.:]$/.test(mm) && (mm.includes('#') || !map.has(mm))) {
          tail = mm.slice(-1) + tail
          mm = mm.slice(0, -1)
        }
        const [pathPart, frag] = mm.split('#')
        const hit = map.get(pathPart)
        if (hit) {
          let to = back(hit.to)
          if (frag !== undefined) {
            const slug = hit.page?.ids.get(frag)
            if (slug) to += `#${slug}`
            else say(f, n, `a mention of ${m}: no heading has the id ${frag}, so it goes to the page`)
          }
          names.push([posix.basename(pathPart), posix.basename(hit.to)])
          return to + tail
        }
        const d = dirs.find(([from]) => pathPart.startsWith(from) || `${pathPart}/` === from)
        const after = line[offset + m.length] ?? ''
        if (d && !/\.adoc$/.test(pathPart) && !/[*{<]/.test(pathPart) && !/[*{<]/.test(after)) {
          return back(d[1] + pathPart.slice(d[0].length)) + (frag !== undefined ? `#${frag}` : '') + tail
        }
        failed = true
        say(f, n, `a mention of an old path it couldn't rewrite: ${m}`)
        return m
      })
      for (const [from, to] of names) {
        out = out.replace(new RegExp(`\`${esc(from)}\``, 'g'), `\`${to}\``)
      }
      // A page named by its file name alone, outside the books' own pages.
      if (!/\.adoc$/.test(f) && !f.startsWith(`${O}/`) && !others.some((d) => f.startsWith(d))) {
        out = out.replace(/(?<![\w./:$-])([\w-]+(?:\/[\w.-]+)*\.adoc)(#[\w-]+)?(?![\w/-])/g, (m, file, frag = '') => {
          const hits = bare.get(file)
          if (!hits) return m
          // A test's page names may be fixtures of an AsciiDoc book (a version
          // not yet converted): a person decides.
          if (fixture) {
            say(f, n, `a page name in a test, left as it is: ${m}`)
            return m
          }
          if (hits.length > 1) {
            failed = true
            say(f, n, `a page name more than one page has: ${file}`)
            return m
          }
          const page = hits[0]
          let to = file.replace(/\.adoc$/, '.md')
          if (page.path !== file && !page.path.endsWith(`/${file}`)) to = posix.join(posix.dirname(file), posix.basename(page.out))
          if (frag) {
            const slug = page.ids?.get(frag.slice(1))
            if (slug) to += `#${slug}`
            else {
              say(f, n, `a mention of ${m}: no heading has the id ${frag.slice(1)}, so it goes to the page`)
            }
          }
          return to
        })
      }
      if (f === 'AGENTS.md' && hasSuccessor) {
        out = out.replace(/`([^`]*--exclude[^`]*)`/g, `\`${AUDIT_FLAGS}\``)
          .replace(AUDIT_SECTION[0], AUDIT_SECTION[1])
        for (const [old, now] of Object.entries(RETIRED)) {
          out = out.replace(new RegExp(`\`${esc(old)}\``, 'g'), `\`${now.replace(/\.adoc$/, '.md')}\``)
        }
        if (/xref:|\.adoc\b|Antora|AsciiDoc/.test(out)) report.add(f, n, `AsciiDoc left in AGENTS.md: ${out.trim().slice(0, 80)}`)
      }
      if (!others.some((d) => f.startsWith(d)) && stray.test(out.replace(mention, ''))) {
        report.add(f, n, `a mention of a module path it couldn't rewrite: ${out.trim().slice(0, 80)}`)
      }
      return out
    }
    if (fixture) lines.forEach((line, i) => rewrite(line, i, true))
    const keepWhole = skipped || (fixture && failed)
    lines.forEach((line, i) => {
      const out = keepWhole ? (skipped ? rewrite(line, i, false) : reportKept(line, i)) : rewrite(line, i, false)
      if (out !== line) {
        lines[i] = out
        changed = true
      }
    })
    if (!changed) continue
    fs.writeFileSync(p, lines.join('\n'))
    // A file that read the old pages, such as a test of a page's examples,
    // may still read them as AsciiDoc.
    if (!/\.(md|adoc)$/.test(f) && !f.startsWith(`${O}/`) && !others.some((d) => f.startsWith(d))) {
      lines.forEach((line, i) => {
        const named = [...line.matchAll(/(?<![\w/-])([\w.-]+\.adoc)\b/g)].some(([, name]) => pageNames.has(name))
        if (named || /\[source,/.test(line)) report.add(f, i + 1, `AsciiDoc left in a file whose paths changed: ${line.trim().slice(0, 80)}`)
      })
    }
  }
}

// ---------- CLI ----------

function main (argv) {
  const args = argv.slice(2)
  const opts = {}
  let book
  for (let i = 0; i < args.length; i++) {
    if (args[i] === '--out') opts.out = args[++i]
    else if (args[i] === '--repo-root') opts.repoRoot = args[++i]
    else if (args[i] === '--keep') (opts.keep ??= []).push(args[++i])
    else if (!book && !args[i].startsWith('-')) book = args[i]
    else {
      process.stderr.write(`adoc-to-md: unknown argument ${args[i]}\n`)
      return 1
    }
  }
  if (!book) {
    process.stderr.write('usage: node manual/tools/adoc-to-md.js [--out DIR] [--repo-root DIR] [--keep RE]... <book>\n')
    return 1
  }
  const items = convertBook(book, opts)
  if (items.length) {
    process.stdout.write('Left for a person:\n')
    for (const { file, line, message } of items) process.stdout.write(`${file}:${line}: ${message}\n`)
  }
  return 0
}

module.exports = { convertBook, convertPage, adocId, plainMd }

if (require.main === module) process.exitCode = main(process.argv)
