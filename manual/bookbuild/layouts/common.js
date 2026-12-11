// What the two layouts share: escaping, the page's head, the nav, and the
// redirect and 404 pages. A layout loads its style sheet and script as files
// from the site, never inline (book-build.adoc, "The site").

// esc escapes text for HTML text and double-quoted attribute values.
export const esc = (s) => String(s ?? '')
  .replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')

// head is a page's <head>: its title, and book.css and book.js from the site's
// root (`root`, relative or absolute, ending in `/`).
export function head ({ title, root }) {
  return `<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>${esc(title)}</title>
<link rel="stylesheet" href="${esc(root)}_/book.css">
<script src="${esc(root)}_/book.js"></script>
</head>`
}

// themeButton is the light and dark theme switch, which book.js wires up.
export const themeButton = '<button class="theme" type="button" aria-label="Switch between light and dark">◐</button>'

// nav renders a version's nav: ctx.nav is [{items}], each item {title, href?,
// on?, internal?, items}. book.js makes an item with items collapsible.
export function nav (ctx) {
  const items = (list) => `<ul>${list.map((item) => {
    const label = item.href
      ? `<a href="${esc(item.href)}"${item.on ? ' class="on" aria-current="page"' : ''}>${esc(item.title)}</a>`
      : `<span class="nav-head">${esc(item.title)}</span>`
    const badge = item.internal ? ' <span class="team-only">Team only</span>' : ''
    const sub = item.items.length ? items(item.items) : ''
    return `<li${sub ? ' class="has-items"' : ''}>${label}${badge}${sub}</li>`
  }).join('')}</ul>`
  return `<nav class="side" aria-label="${esc(ctx.book.title)}">${ctx.nav.filter((group) => group.items.length).map((group) => items(group.items)).join('')}</nav>`
}

// redirect is a page that sends the browser on to href (relative to it), with
// a link for a browser that doesn't follow it.
export function redirect ({ href, title, root }) {
  return `<!doctype html>
<html lang="en">
${head({ title, root }).replace('</head>', `<meta http-equiv="refresh" content="0; url=${esc(href)}">\n</head>`)}
<body>
<main class="main"><p><a href="${esc(href)}">${esc(title)}</a></p></main>
</body>
</html>
`
}

// notFound is the site's 404.html. Its host serves it at any path, so it links
// from the site's base path, ctx.base.
export function notFound ({ site, base }) {
  return `<!doctype html>
<html lang="en">
${head({ title: `Not found · ${site.title}`, root: base })}
<body>
<header class="top"><a class="brand" href="${esc(base)}">${esc(site.title)}</a>${themeButton}</header>
<main class="main"><article class="doc"><h1>Page not found</h1><p><a href="${esc(base)}">Back to ${esc(site.title)}</a></p></article></main>
</body>
</html>
`
}
