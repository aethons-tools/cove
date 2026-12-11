// The team layout (book-build.adoc, "The site"): the page and its nav, with the
// book and version panel, the version switcher, the Next and Goal banners, and
// search (Pagefind, which book.js loads), with an "In this book" filter.
import { esc, head, nav, notFound, themeButton } from './common.js'

const BANNERS = {
  next: 'Merged, not released yet.',
  goal: 'How it should work, not necessarily how it works today.'
}

// page returns a whole HTML page. ctx: {site: {title}, root, book: {name,
// title}, version: {name, label}, versions: [{label, href, on, missing}],
// books: [{name, title, on, versions: [{label, href, on}]}], page: {title,
// html, internal}, nav} (site.js, layoutContext), every href relative to the
// page.
export function page (ctx) {
  const banner = BANNERS[ctx.version.name]
  return `<!doctype html>
<html lang="en">
${head({ title: `${ctx.page.title} · ${ctx.book.title} · ${ctx.version.label}`, root: ctx.root })}
<body data-root="${esc(ctx.root)}" data-book="${esc(ctx.book.name)}">
<header class="top">
<a class="brand" href="${esc(ctx.root)}index.html">${esc(ctx.site.title)}</a>
${books(ctx)}
<div class="search" role="search">
<input id="search-input" type="search" placeholder="Search the books" aria-label="Search the books">
<label class="filter"><input id="search-book" type="checkbox"> In this book</label>
<ol id="search-results" class="results" hidden></ol>
</div>
<nav class="versions" aria-label="Version">${ctx.versions.map((v) =>
  `<a href="${esc(v.href)}"${classes(v.on && 'on', v.missing && 'missing')}${v.missing ? ' title="Not in this version: its start page"' : ''}>${esc(v.label)}</a>`).join('')}</nav>
${themeButton}
</header>
<div class="layout">
${nav(ctx)}
<main class="main">
${banner ? `<p class="banner">${esc(banner)}</p>\n` : ''}${ctx.page.internal ? '<p><span class="team-only">Team only</span></p>\n' : ''}<article class="doc" data-pagefind-body data-pagefind-filter="book:${esc(ctx.book.name)}" data-pagefind-meta="version:${esc(ctx.version.label)}">
${ctx.page.html}
</article>
</main>
</div>
</body>
</html>
`
}

// books is the book's name and the "…" button that opens the book and version
// panel: every book and each of its versions.
function books (ctx) {
  return `<div class="book"><span class="book-name">${esc(ctx.book.title)}</span>
<details class="panel"><summary aria-label="Books and versions">…</summary>
<ul>${ctx.books.map((b) => `<li><span${classes(b.on && 'on')}>${esc(b.title)}</span> ${b.versions.map((v) =>
  `<a href="${esc(v.href)}"${classes(v.on && 'on')}>${esc(v.label)}</a>`).join(' ')}</li>`).join('')}</ul>
</details></div>`
}

// classes is a class attribute of the names given, or nothing.
function classes (...names) {
  const on = names.filter(Boolean)
  return on.length ? ` class="${on.join(' ')}"` : ''
}

export { notFound }
