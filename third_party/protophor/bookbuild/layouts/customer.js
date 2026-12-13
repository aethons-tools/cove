// The customer layout (book-build.md, "The site"): the page, its nav, and
// the link back to the app the manual is part of, as protophor.yml's
// site.customer.back sets it. No search and no versions: the customer manual
// is Released alone, and an app's policy for its manual may allow no
// WebAssembly (Jam's for /app/manual/ does).
import { esc, head, nav, notFound, themeButton } from './common.js'

// page returns a whole HTML page; ctx is the team layout's, with site.back,
// the link back ({text, href}), or null for none.
export function page (ctx) {
  return `<!doctype html>
<html lang="en">
${head({ title: `${ctx.page.title} · ${ctx.book.title}`, root: ctx.root })}
<body>
<header class="top">
<a class="brand" href="${esc(ctx.start)}">${esc(ctx.site.title)}</a>
${ctx.site.back ? `<nav class="back" aria-label="${esc(ctx.site.back.text)}"><a href="${esc(ctx.site.back.href)}">${esc(ctx.site.back.text)}</a></nav>\n` : ''}${themeButton}
</header>
<div class="layout">
${nav(ctx)}
<main class="main">
<article class="doc">
${ctx.page.html}
</article>
</main>
</div>
</body>
</html>
`
}

export { notFound }
