// The check worker: runs the request tooling for Check (check.js) off the
// server's main thread, as each takes seconds on a large repository: for
// workerData's request ({wt: its worktree, id}), it posts {overlay} (the
// request and its after applied, with places) and then {check} (`just
// request check`'s findings), or for either {error, of: 'overlay' or
// 'check'}.
import { parentPort, workerData } from 'node:worker_threads'
import { tooling } from './check.js'

// No top-level await: sea/build.js bundles it as CommonJS.
const { wt, id } = workerData
tooling().then((t) => {
  for (const [of, f] of [['overlay', () => t.overlay(wt, [id], { places: true })], ['check', () => t.check(wt)]]) {
    try {
      parentPort.postMessage({ [of]: f() })
    } catch (err) {
      parentPort.postMessage({ of, error: err.message })
    }
  }
}, (err) => {
  for (const of of ['overlay', 'check']) parentPort.postMessage({ of, error: `the request tooling did not load: ${err.message}` })
})
