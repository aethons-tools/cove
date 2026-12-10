// Antora extension: shows where a goal book differs from its main book
// (standards/README.md, "Changes"). For each version it lists, it compares
// every page with the same page in another version, block by block, when the
// site builds both (the team site builds goal beside current or next):
//   - the book's Changes page (`changes.adoc` in ROOT) has one section per
//     change issue, written by the author: its id (`[#cov-470]`), a title and
//     the description of the change. The extension puts the Changes page at the
//     top of the version's nav and ends each section with links to its change
//     sites;
//   - the author marks each changed block or section with the change it belongs
//     to (`[change=cov-470]`; on a section, its blocks inherit it; `:page-change:`
//     in a page header, the whole page), and the place of removed text that has
//     no new text with `change::cov-470[]`. A page or a whole removed page
//     is listed with `change::cov-470[removed=old-page.adoc]`;
//   - each change site shows the old text, marks the new text, has an anchor
//     (`change-cov-470-1`), and links to the change and to the previous and next
//     site of that change, in nav order.
// It fails on a difference with no mark, a mark naming no section of the
// Changes page, and a section with no change site (shipped: drop it); with
// `unmarked: show` (the site, while goal waits for a sync) it fails on none and
// shows unmarked differences as the change "Not marked". Built without the
// compared version (`just books` on goal), it only hides the marks.
//
// Playbook:
//   antora:
//     extensions:
//     - require: ./standards/extensions/changes.js   # relative to the playbook
//       versions: {goal: current}   # each version with changes: the version it is compared with
//       page: changes.adoc          # optional: the Changes page in each component's ROOT module
//       unmarked: error             # optional: error (the default) or show
'use strict'

const path = require('node:path').posix

const MARK = 'change-mark'
// The change of differences with no mark, when `unmarked: show`.
const UNMARKED = 'unmarked'

function register ({ config }) {
  const versions = config.versions
  if (versions == null || typeof versions !== 'object' || Array.isArray(versions) || !Object.keys(versions).length) {
    throw new Error('changes.js needs `versions`: a map of each version with changes to the version it is compared with')
  }
  const pageName = config.page ?? 'changes.adoc'
  const unmarked = config.unmarked ?? 'error'
  if (unmarked !== 'error' && unmarked !== 'show') throw new Error('changes.js: `unmarked` must be error or show')
  const show = unmarked === 'show'
  const { loadAsciiDoc } = this.require('@antora/asciidoc-loader')
  // Per page (by file object): the plan its tree processor applies.
  const plans = new Map()
  // Per compared component version ("name@version"): its change sites, its
  // Changes page and the change ids its marks name.
  const books = new Map()
  const errors = []
  let probing = false

  this.once('beforeProcess', ({ siteAsciiDocConfig }) => {
    siteAsciiDocConfig.extensions = [...(siteAsciiDocConfig.extensions ?? []), { register: registerAsciiDoc }]
  })

  this.once('contentClassified', ({ contentCatalog }) => {
    for (const component of contentCatalog.getComponents()) {
      for (const cv of component.versions) {
        const baseVersion = versions[cv.version]
        if (baseVersion == null) continue
        const base = contentCatalog.getComponentVersion(component.name, String(baseVersion))
        if (base) compare(contentCatalog, component.name, cv, base)
      }
    }
  })

  this.once('navigationBuilt', ({ contentCatalog }) => {
    for (const book of books.values()) finish(contentCatalog, book)
    if (errors.length && !show) throw new Error('changes.js:\n  ' + errors.join('\n  '))
  })

  // compare plans the change sites of component version cv against base.
  function compare (contentCatalog, name, cv, base) {
    const pages = (version) =>
      contentCatalog.getPages((p) => p.src.component === name && p.src.version === version && p.src.mediaType === 'text/asciidoc')
    const key = (p) => p.src.module + ':' + p.src.relative
    const basePages = new Map(pages(base.version).map((p) => [key(p), p]))
    const book = { cv, base, sites: [], changesPage: null, ids: new Set(), used: new Map(), removed: [] }
    books.set(name + '@' + cv.version, book)
    probing = true
    try {
      for (const page of pages(cv.version)) {
        if (page.src.module === 'ROOT' && page.src.relative === pageName) {
          book.changesPage = page
          plans.set(page, { changes: true, book })
          for (const m of probe(contentCatalog, page, cv).marks) {
            use(book, m.id, page)
            if (m.removed) book.removed.push({ id: m.id, removed: m.removed, page })
          }
          continue
        }
        const goal = probe(contentCatalog, page, cv)
        const old = basePages.get(key(page))
        basePages.delete(key(page))
        const plan = { book, page, units: goal.units.length, edits: [], marks: new Map() }
        plans.set(page, plan)
        for (const m of goal.marks) use(book, m.id, page)
        for (const m of goal.marks.filter((m) => m.removed)) book.removed.push({ id: m.id, removed: m.removed, page })
        if (!old) {
          const id = goal.pageChange ?? (show ? UNMARKED : null)
          if (!id) {
            errors.push(`${page.src.path}: a new page with no mark: give it :page-change: <change>`)
            continue
          }
          use(book, id, page)
          const edit = { id, at: 0, newPage: true, old: [], inserted: [] }
          plan.edits.push(edit)
          book.sites.push({ page, edit })
          continue
        }
        diff(book, plan, page, goal, probe(contentCatalog, old, base))
      }
    } finally {
      probing = false
    }
    for (const [, old] of basePages) {
      if (old.src.module === 'ROOT' && old.src.relative === pageName) continue
      if (!book.removed.some((r) => r.removed === old.src.relative || r.removed === old.src.module + ':' + old.src.relative)) {
        if (show) book.removed.push({ id: UNMARKED, removed: old.src.relative })
        else errors.push(`${cv.version}: ${old.src.module}:${old.src.relative} is only in ${base.version}: list it with change::<change>[removed=${old.src.relative}]`)
      }
    }
  }

  // probe loads page (its source, before conversion) and returns its units: the
  // doc title, every section title and every block outside a section, each with
  // the HTML it converts to; its change marks; and :page-change:.
  function probe (contentCatalog, page, cv) {
    const doc = loadAsciiDoc(page, contentCatalog, cv.asciidoc)
    const units = []
    const marks = []
    walk(doc, units, marks)
    for (const u of units) u.html = u.node === doc ? 'title:' + (doc.getDocumentTitle() ?? '') : html(u.node)
    return { units, marks, pageChange: doc.getAttribute('page-change') }
  }

  // diff records the edits that turn base's units into goal's, by change.
  function diff (book, plan, page, goal, base) {
    const g = goal.units
    const b = base.units
    for (const hunk of hunks(b.map((u) => u.html), g.map((u) => u.html))) {
      const marks = goal.marks.filter((m) => !m.removed && m.at >= hunk.g0 && m.at <= hunk.g1)
      const runs = []
      for (let i = hunk.g0; i < hunk.g1; i++) {
        const id = markOf(g[i].node, goal.pageChange) ?? marks[0]?.id ?? (show ? UNMARKED : null)
        if (!id) {
          errors.push(`${page.src.path}: changed text with no mark: ${describe(g[i])}`)
          continue
        }
        use(book, id, page)
        const run = runs[runs.length - 1]
        if (run?.id === id && run.end === i) run.end = i + 1
        else runs.push({ id, start: i, end: i + 1 })
      }
      // The removed text goes with the first mark in the hunk, else with the
      // first run: shown at the mark when no run is of its change.
      const removed = b.slice(hunk.b0, hunk.b1).map((u) => u.html)
      const removedId = marks[0]?.id ?? runs[0]?.id ?? (show ? UNMARKED : null)
      if (removed.length && !removedId && hunk.g0 === hunk.g1) {
        errors.push(`${page.src.path}: removed text with no mark: put change::<change>[] where it was (${describe(b[hunk.b0])})`)
      }
      const owner = runs.find((r) => r.id === removedId)
      if (removed.length && removedId && !owner) {
        const mark = marks[0]
        plan.edits.push({ id: removedId, at: mark?.at ?? hunk.g0, mark: mark?.index, old: removed, inserted: [] })
      }
      for (const run of runs) {
        plan.edits.push({ id: run.id, at: run.start, old: run === owner ? removed : [], inserted: range(run.start, run.end) })
      }
    }
    for (const edit of plan.edits) book.sites.push({ page, edit })
  }

  function use (book, id, page) {
    if (!book.used.has(id)) book.used.set(id, page)
  }

  // registerAsciiDoc registers the change:: block macro and the tree processor
  // that applies a page's plan.
  function registerAsciiDoc (registry, { file }) {
    registry.blockMacro('change', function () {
      this.process((parent, target, attrs) => {
        return this.createBlock(parent, 'pass', '', { [MARK]: target, ...(attrs.removed && { 'change-removed': attrs.removed }) })
      })
    })
    registry.treeProcessor(function () {
      const processor = this
      this.process((doc) => {
        if (probing) return
        const plan = plans.get(file)
        if (plan?.changes) return changesPage(processor, doc, plan.book)
        if (!plan) return
        const units = []
        walk(doc, units, [])
        if (units.length !== plan.units) {
          errors.push(`${file.src.path}: the page converted to ${units.length} blocks, not the ${plan.units} it was compared by`)
          return
        }
        // Last first, so an insert does not move the blocks a later edit names.
        for (const edit of [...plan.edits].sort((a, b) => b.at - a.at)) {
          edit.anchor = `change-${edit.id}-${plan.edits.filter((e) => e.id === edit.id).indexOf(edit) + 1}`
          for (const i of edit.inserted) {
            const node = units[i].node
            if (node !== doc) node.addRole('change-new')
          }
          const box = processor.createBlock(doc, 'pass', siteHtml(edit), {})
          if (edit.mark != null) {
            replace(markBlocks(doc)[edit.mark], box)
          } else if (edit.newPage) {
            insert(doc, 0, box)
          } else if (edit.at >= units.length) {
            // Removed text at the end of the page: after the last block.
            const last = units[units.length - 1]?.node ?? doc
            const parent = last === doc || last.getContext() === 'section' ? last : last.getParent()
            insert(parent, parent === last ? parent.getBlocks().length : parent.getBlocks().indexOf(last) + 1, box)
          } else {
            const node = units[edit.at].node
            if (node === doc) insert(doc, 0, box)
            else if (node.getContext() === 'section' && edit.inserted.length) insert(node, 0, box)
            else insert(node.getParent(), node.getParent().getBlocks().indexOf(node), box)
          }
        }
      })
    })
  }

  // changesPage ends each level-1 section of the Changes page with a list of
  // its change sites (filled in at navigationBuilt).
  function changesPage (processor, doc, book) {
    for (const section of doc.getSections()) {
      const id = section.getId()
      book.ids.add(id)
      section.addRole('change')
      section.getBlocks().push(processor.createBlock(section, 'pass', `<!--jam-change-sites:${id}-->`, {}))
    }
  }

  // finish checks a book's marks against its Changes page, puts the page at
  // the top of the nav, and fills in the links between change sites.
  function finish (contentCatalog, book) {
    const { cv } = book
    if (!book.changesPage) {
      if (book.used.size && !show) errors.push(`${cv.version}: differs from ${book.base.version} but has no ${pageName}`)
      return
    }
    for (const [id, page] of book.used) {
      if (!book.ids.has(id) && id !== UNMARKED) errors.push(`${page.src.path}: the mark ${id} names no section of ${pageName}`)
    }
    for (const id of book.ids) {
      if (!book.used.has(id)) errors.push(`${book.changesPage.src.path}: ${id} has no change site: if it shipped, drop its section`)
    }
    if (book.used.has(UNMARKED) || book.removed.some((r) => r.id === UNMARKED)) {
      book.ids.add(UNMARKED)
      book.changesPage.contents = Buffer.concat([
        book.changesPage.contents,
        Buffer.from(
          `\n<div class="sect1 change change-unmarked">\n<h2 id="${UNMARKED}"><a class="anchor" href="#${UNMARKED}"></a>Not marked</h2>\n` +
            `<div class="sectionbody">\n<div class="paragraph"><p>Differences no change marks yet: goal may be behind main until the next sync.</p></div>\n` +
            `<!--jam-change-sites:${UNMARKED}-->\n</div>\n</div>`
        ),
      ])
    }
    const changesUrl = book.changesPage.pub.url
    const menu = cv.navigation?.[0]
    if (menu) {
      menu.items = [{ content: 'Changes', url: changesUrl, urlType: 'internal' }, ...(menu.items ?? [])]
    }
    const order = navOrder(cv.navigation ?? [])
    const rank = (page) => order.get(page.pub.url) ?? order.size
    const sites = book.sites
      .filter((s) => s.page.out && s.edit.anchor)
      .map((s, i) => ({ ...s, i }))
      .sort((a, b) => rank(a.page) - rank(b.page) || a.page.src.path.localeCompare(b.page.src.path) || a.edit.at - b.edit.at || a.i - b.i)
    const byId = new Map()
    for (const s of sites) byId.set(s.edit.id, [...(byId.get(s.edit.id) ?? []), s])
    const titles = sectionTitles(book.changesPage)
    titles.set(UNMARKED, 'Not marked')
    for (const [id, list] of byId) {
      list.forEach((s, n) => {
        const href = (to, hash) => relative(s.page.pub.url, to) + '#' + hash
        const prev = list[n - 1]
        const next = list[n + 1]
        const nav =
          `<a class="change-name" href="${href(changesUrl, id)}">${titles.get(id) ?? id}</a>` +
          `<span class="change-count">${n + 1} of ${list.length}</span>` +
          (prev ? `<a class="change-prev" href="${href(prev.page.pub.url, prev.edit.anchor)}">‹ Previous</a>` : '<span class="change-prev"></span>') +
          (next ? `<a class="change-next" href="${href(next.page.pub.url, next.edit.anchor)}">Next ›</a>` : '<span class="change-next"></span>')
        replaceIn(s.page, `<!--jam-change-nav:${s.edit.anchor}-->`, nav)
      })
    }
    for (const id of book.ids) {
      const list = byId.get(id) ?? []
      const removed = book.removed.filter((r) => r.id === id)
      const items = [
        ...list.map((s, n) => {
          const title = s.page.asciidoc?.doctitle ?? s.page.src.relative
          return `<li><a href="${relative(changesUrl, s.page.pub.url)}#${s.edit.anchor}">${title}</a> (${n + 1})</li>`
        }),
        ...removed.map((r) => `<li>Removed page: <code>${escape(r.removed)}</code></li>`),
      ]
      const html = items.length ? `<div class="ulist change-sites"><ul>${items.join('')}</ul></div>` : ''
      replaceIn(book.changesPage, `<!--jam-change-sites:${id}-->`, html)
    }
  }

  // siteHtml is a change site's box: its anchor, the links between sites
  // (filled in at navigationBuilt) and the old text.
  function siteHtml (edit) {
    const old = edit.old.length
      ? `<div class="change-old"><div class="change-label">Old</div>${edit.old.map(oldHtml).join('\n')}</div>`
      : `<div class="change-old change-none"><div class="change-label">Old</div><p>${edit.newPage ? 'This page is new.' : 'Nothing: the text below is new.'}</p></div>`
    const what = edit.inserted.length || edit.newPage ? '' : '<p class="change-gone">Removed here; nothing replaces it.</p>'
    return (
      `<div class="change-site" id="${edit.anchor}">` +
      `<div class="change-nav"><!--jam-change-nav:${edit.anchor}--></div>${old}${what}</div>`
    )
  }
}

// walk collects node's units (see probe) and change marks, in document order.
// A mark's `at` is the number of units before it; `index`, its place among
// the marks.
function walk (node, units, marks) {
  if (node.getContext() === 'document' && node.hasHeader?.() && node.getDocumentTitle()) units.push({ node })
  for (const block of node.getBlocks()) {
    if (block.getAttribute(MARK) != null) {
      marks.push({ id: block.getAttribute(MARK), removed: block.getAttribute('change-removed'), at: units.length, index: marks.length })
    } else if (block.getContext() === 'section') {
      units.push({ node: block })
      walk(block, units, marks)
    } else if (block.getContext() === 'preamble') {
      walk(block, units, marks)
    } else {
      units.push({ node: block })
    }
  }
}

function markBlocks (doc) {
  const found = []
  ;(function visit (node) {
    for (const block of node.getBlocks()) {
      if (block.getAttribute(MARK) != null) found.push(block)
      else if (block.getContext() === 'section' || block.getContext() === 'preamble') visit(block)
    }
  })(doc)
  return found
}

// markOf is the change a node is marked with, its own or its nearest
// section's, else the page's.
function markOf (node, pageChange) {
  for (let n = node; n && n.getContext() !== 'document'; n = n.getParent()) {
    if (n === node || n.getContext() === 'section') {
      const id = n.getAttribute('change')
      if (id) return id
    }
  }
  return pageChange
}

// html is a unit's comparison key and old text: a section's level and title,
// or a block's HTML.
function html (node) {
  if (node.getContext() === 'section') return `<h${node.getLevel() + 1} class="change-title">${node.getTitle()}</h${node.getLevel() + 1}>`
  return node.convert()
}

function oldHtml (html) {
  return html.startsWith('title:') ? `<h1 class="change-title">${html.slice(6)}</h1>` : html.replace(/\sid="[^"]*"/g, '')
}

function describe (unit) {
  if (!unit) return 'at the end'
  const text = unit.html.replace(/<[^>]*>/g, ' ').replace(/\s+/g, ' ').trim()
  return '"' + (text.length > 60 ? text.slice(0, 57) + '...' : text) + '"'
}

// hunks returns the runs where b and g differ: b[b0..b1) became g[g0..g1),
// by their longest common subsequence.
function hunks (b, g) {
  const n = b.length
  const m = g.length
  const lcs = Array.from({ length: n + 1 }, () => new Uint32Array(m + 1))
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) lcs[i][j] = b[i] === g[j] ? lcs[i + 1][j + 1] + 1 : Math.max(lcs[i + 1][j], lcs[i][j + 1])
  }
  const out = []
  let i = 0
  let j = 0
  let open = null
  while (i < n || j < m) {
    if (i < n && j < m && b[i] === g[j]) {
      if (open) out.push({ ...open, b1: i, g1: j })
      open = null
      i++
      j++
      continue
    }
    open ??= { b0: i, g0: j }
    if (j < m && (i >= n || lcs[i][j + 1] >= lcs[i + 1][j])) j++
    else i++
  }
  if (open) out.push({ ...open, b1: i, g1: j })
  return out
}

function range (start, end) {
  return Array.from({ length: end - start }, (_, k) => start + k)
}

function insert (parent, at, block) {
  block.parent = parent
  parent.getBlocks().splice(at, 0, block)
}

function replace (old, block) {
  const siblings = old.getParent().getBlocks()
  block.parent = old.getParent()
  siblings.splice(siblings.indexOf(old), 1, block)
}

function navOrder (menus) {
  const order = new Map()
  const visit = (items) => {
    for (const item of items ?? []) {
      if (item.urlType === 'internal' && item.url && !order.has(item.url.split('#')[0])) order.set(item.url.split('#')[0], order.size)
      visit(item.items)
    }
  }
  for (const menu of menus) visit(menu.items)
  return order
}

function sectionTitles (page) {
  const titles = new Map()
  const html = page.contents.toString()
  for (const m of html.matchAll(/<h2 id="([^"]+)"[^>]*>(.*?)<\/h2>/g)) titles.set(m[1], m[2].replace(/<a class="anchor"[^>]*><\/a>/, ''))
  return titles
}

function replaceIn (page, token, html) {
  page.contents = Buffer.from(page.contents.toString().replace(token, () => html))
}

function relative (from, to) {
  const rel = path.relative(path.dirname(from), to)
  return rel || path.basename(to)
}

function escape (text) {
  return String(text).replace(/[&<>"]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;' })[c])
}

module.exports = { register }
