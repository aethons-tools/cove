// The diagram worker: renders a page with its diagrams off the server's main
// thread. Rendering a diagram runs mmdc synchronously, which takes seconds;
// here it only fills the diagrams' cache, so the server's own render with
// diagrams that follows finds every SVG cached. An AsciiDoc page renders
// with diagrams.js (standards/extensions/); a Markdown page ({kind:
// 'markdown', dir: its book's folder, path: its path in the book}) with the
// book build's diagrams plugin.
import { parentPort, workerData } from 'node:worker_threads'
import { Catalog } from './catalog.js'
import { bookbuild, diagrams, render } from './render.js'

let ext = null

parentPort.on('message', async ({ id, kind, wt, dir, path, text }) => {
  try {
    if (kind === 'markdown') {
      const { catalog, render: renderBook } = await bookbuild()
      const c = catalog(dir)
      const page = c.pages.get(path)
      if (!page) throw new Error(`${path} is not a page of the book`)
      c.pages.set(path, { ...page, text })
      await renderBook(c, path, { build: 'team', diagrams: { missing_browser: 'note' } })
    } else {
      ext ??= diagrams(workerData)
      const catalog = await new Catalog(wt).load()
      render(catalog, path, text, { diagrams: ext })
    }
    parentPort.postMessage({ id })
  } catch (err) {
    parentPort.postMessage({ id, error: err.message })
  }
})
