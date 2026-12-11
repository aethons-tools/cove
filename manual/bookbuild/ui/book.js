// book.js: the books' one script (book-build.adoc, "The site"), loaded as a
// file by both layouts: the light and dark theme switch, collapsible sections
// in the nav, and, on the team site, search with Pagefind.
(function () {
  const root = document.documentElement
  const stored = () => { try { return localStorage.getItem('book-theme') } catch { return null } }
  // Set before the body is drawn, so a dark page doesn't flash light.
  if (stored()) root.dataset.theme = stored()

  document.addEventListener('DOMContentLoaded', () => {
    for (const button of document.querySelectorAll('button.theme')) {
      button.addEventListener('click', () => {
        const dark = root.dataset.theme ? root.dataset.theme === 'dark' : matchMedia('(prefers-color-scheme: dark)').matches
        root.dataset.theme = dark ? 'light' : 'dark'
        try { localStorage.setItem('book-theme', root.dataset.theme) } catch {}
      })
    }
    collapsible()
    search()
  })

  // collapsible gives each nav item with items under it a button that folds
  // them; an item stays open while it holds the current page.
  function collapsible () {
    for (const li of document.querySelectorAll('nav.side li.has-items')) {
      const button = document.createElement('button')
      button.type = 'button'
      button.className = 'fold'
      const open = !!li.querySelector('a[aria-current]') || !li.parentElement.closest('li')
      button.setAttribute('aria-expanded', String(open))
      button.setAttribute('aria-label', 'Show or hide the pages under this one')
      li.classList.toggle('folded', !open)
      button.addEventListener('click', () => {
        const folded = li.classList.toggle('folded')
        button.setAttribute('aria-expanded', String(!folded))
      })
      li.prepend(button)
    }
  }

  // search runs Pagefind's index in the site's pagefind/ folder: the team
  // layout's search box, with "In this book" filtering on the book's name.
  function search () {
    const input = document.getElementById('search-input')
    const results = document.getElementById('search-results')
    const inBook = document.getElementById('search-book')
    if (!input || !results) return
    const base = new URL(document.body.dataset.root || './', location.href)
    let pagefind
    let pending = 0
    const load = () => {
      pagefind ??= import(new URL('pagefind/pagefind.js', base).href).then(async (pf) => {
        await pf.options({ baseUrl: base.pathname })
        return pf
      })
      return pagefind
    }
    const run = async () => {
      const query = input.value.trim()
      const mine = ++pending
      if (!query) {
        results.hidden = true
        results.replaceChildren()
        return
      }
      let found
      try {
        const pf = await load()
        const filters = inBook?.checked ? { book: document.body.dataset.book } : {}
        found = await pf.debouncedSearch(query, { filters }, 200)
        if (found === null || mine !== pending) return
        found = await Promise.all(found.results.slice(0, 10).map((r) => r.data()))
      } catch {
        found = null
      }
      if (mine !== pending) return
      results.replaceChildren(...(found === null
        ? [item('Search is not available here.')]
        : found.length
          ? found.map((d) => {
            const li = document.createElement('li')
            const a = document.createElement('a')
            a.href = d.url
            a.textContent = d.meta.title ?? d.url
            const version = document.createElement('span')
            version.className = 'version'
            version.textContent = d.meta.version ?? ''
            const excerpt = document.createElement('p')
            excerpt.innerHTML = d.excerpt // Pagefind's own text, with <mark>s
            li.append(a, ' ', version, excerpt)
            return li
          })
          : [item('No pages found.')]))
      results.hidden = false
    }
    const item = (text) => {
      const li = document.createElement('li')
      li.textContent = text
      return li
    }
    input.addEventListener('focus', () => { load().catch(() => {}) }, { once: true })
    input.addEventListener('input', run)
    inBook?.addEventListener('change', run)
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Escape') {
        input.value = ''
        run()
      }
    })
  }
})()
