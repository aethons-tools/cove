// The diagram worker: renders a page with diagrams.js off the server's main
// thread. diagrams.js runs mmdc synchronously, which takes seconds; here it
// only fills diagrams.js's cache, so the server's own render with diagrams
// that follows finds every SVG cached.
import { parentPort, workerData } from 'node:worker_threads'
import { Catalog } from './catalog.js'
import { diagrams, render } from './render.js'

const ext = diagrams(workerData)

parentPort.on('message', async ({ id, wt, path, text }) => {
  try {
    const catalog = await new Catalog(wt).load()
    render(catalog, path, text, { diagrams: ext })
    parentPort.postMessage({ id })
  } catch (err) {
    parentPort.postMessage({ id, error: err.message })
  }
})
