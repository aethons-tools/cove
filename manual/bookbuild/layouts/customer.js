// The customer layout (book-build.adoc, "The site"): the page, its nav, and
// links back into Jam, as manual/ui/ has. No search and no versions: the
// customer manual is Released alone, and Jam's policy for /app/manual/ allows
// no WebAssembly.
import { esc, head, nav, notFound, themeButton } from './common.js'

// page returns a whole HTML page; ctx is the team layout's, with site.jam, the
// path of the Jam app the manual links back to.
export function page (ctx) {
  return `<!doctype html>
<html lang="en">
${head({ title: `${ctx.page.title} · ${ctx.book.title}`, root: ctx.root })}
<body>
<header class="top">
<a class="brand" href="${esc(ctx.start)}">${esc(ctx.site.title)}</a>
<nav class="jam" aria-label="Jam"><a href="${esc(ctx.site.jam)}">Back to Jam</a></nav>
${themeButton}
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
