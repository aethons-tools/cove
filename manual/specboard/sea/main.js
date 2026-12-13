// bin/specboard's main: the spec whiteboard as one executable, a Node single
// executable application that build.js bundles this into
// (metafore/books/architecture/specboard-skill.md). It holds the server and
// the client; everything else is in lib/ beside bin/: the server's packages
// in lib/specboard/node_modules/, the book build's packages in
// lib/books/node_modules/, and the book build in lib/bookbuild/.
import { spawn } from 'node:child_process'
import { constants } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { getAsset } from 'node:sea'
import { pathToFileURL } from 'node:url'
import { Worker } from 'node:worker_threads'
import { version } from '../package.json'

const LIB = resolve(dirname(process.execPath), '..', 'lib')

// What `just specboard` runs node with, so what it fetches goes through the
// studio's proxy and trusts the studio's certificates. An executable
// takes no node options and Node 22 can't turn either on once started, so
// bin/specboard starts itself again with them in its environment. What it
// starts (mmdc, Check's builds) inherits them and runs at once.
const NODE_OPTIONS = ['--use-system-ca', '--disable-warning=UNDICI-EHPA']
const options = (process.env.NODE_OPTIONS ?? '').split(/\s+/)
if (process.env.NODE_USE_ENV_PROXY !== '1' || NODE_OPTIONS.some((o) => !options.includes(o))) {
  const child = spawn(process.execPath, process.argv.slice(2), {
    stdio: 'inherit',
    env: { ...process.env, SPECBOARD_PARENT: String(process.pid), NODE_USE_ENV_PROXY: '1', NODE_OPTIONS: [...options, ...NODE_OPTIONS.filter((o) => !options.includes(o))].join(' ').trim() },
  })
  // The child gets a signal sent to this process too, and stops on its own
  // terms (the server writes what the editors typed).
  for (const sig of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(sig, () => child.kill(sig))
  child.on('exit', (code, sig) => process.exit(code ?? 128 + constants.signals[sig]))
} else {
  // Started so by bin/specboard: stop as on SIGTERM when it is gone (killed
  // with SIGKILL, which it can't pass on), not serve on.
  const parent = process.env.SPECBOARD_PARENT
  delete process.env.SPECBOARD_PARENT
  if (parent === String(process.ppid)) {
    setInterval(() => { if (String(process.ppid) !== parent) process.kill(process.pid, 'SIGTERM') }, 1000).unref()
  }
  main()
}

async function main () {
  const [first, ...args] = process.argv.slice(2)
  // `specboard <file>.js <arg>...` runs the file as `node <file>.js` would,
  // so code that starts a script with process.execPath (diagrams.js
  // starting mmdc) runs it. It is loaded with import(): a CommonJS file
  // has no require.main.
  if (first?.endsWith('.js')) {
    const file = resolve(first)
    process.argv = [process.execPath, file, ...args]
    await import(pathToFileURL(file).href).catch((err) => {
      console.error(err)
      process.exit(1)
    })
    return
  }
  const { run } = await import('../bin/cli.js')
  await run(process.argv.slice(2), {
    name: 'specboard',
    root: process.cwd(),
    home: join(LIB, 'specboard'),
    books: join(LIB, 'books'),
    bookbuild: join(LIB, 'bookbuild'),
    version,
    app: {
      bundle: async () => Buffer.from(getAsset('app.js')),
      client: async (name) => Buffer.from(getAsset(name)),
      mmdc: join(LIB, 'books', 'node_modules', '@mermaid-js', 'mermaid-cli', 'src', 'cli.js'),
      options: {
        check: { build: [process.execPath, 'build'], worker: (workerData) => new Worker(getAsset('check-worker.js', 'utf8'), { eval: true, workerData }) },
        preview: { worker: (workerData) => new Worker(getAsset('diagram-worker.js', 'utf8'), { eval: true, workerData }) },
      },
    },
  }).catch((err) => {
    console.error(`specboard: ${err.stack || err}`)
    process.exit(2)
  })
}
