// The diagram worker: renders a page with its diagrams off the server's main
// thread. Rendering a diagram runs mmdc synchronously, which takes seconds;
// here it only fills the diagrams' cache, so the server's own render with
// diagrams that follows finds every SVG cached. A page ({dir: its book's
// folder, written with the request applied (catalog.js), path: its path in
// the book, text: its marked text, titles: the requests' titles}) renders
// with the book build's diagrams plugin, with workerData's options (cache_dir,
// mmdc).
import { parentPort, workerData } from 'node:worker_threads'
import { bookbuild } from './render.js'

parentPort.on('message', async ({ id, dir, path, text, titles }) => {
  try {
    const { catalog, render } = await bookbuild()
    const c = catalog(dir)
    const page = c.pages.get(path)
    if (!page) throw new Error(`${path} is not a page of the book`)
    c.pages.set(path, { ...page, text })
    await render(c, path, { build: 'team', overlay: { titles }, diagrams: { ...workerData, missing_browser: 'note' } })
    parentPort.postMessage({ id })
  } catch (err) {
    parentPort.postMessage({ id, error: err.message })
  }
})
