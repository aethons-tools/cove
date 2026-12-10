// bin/specboard's main: the spec whiteboard as one executable, a Node single
// executable application that build.js bundles this into
// (docs/modules/ROOT/pages/specboard-skill.adoc). It holds the server and
// the client; everything else is in lib/ beside bin/: the server's packages
// in lib/specboard/node_modules/, the books' build in lib/books/node_modules/
// and the books' extensions in lib/standards/extensions/.
import { dirname, join, resolve } from 'node:path'
import { getAsset } from 'node:sea'
import { pathToFileURL } from 'node:url'
import { Worker } from 'node:worker_threads'
import { version } from '../package.json'

const LIB = resolve(dirname(process.execPath), '..', 'lib')

async function main () {
  const [first, ...args] = process.argv.slice(2)
  // `specboard <file>.js <arg>...` runs the file as `node <file>.js` would,
  // so code that starts a script with process.execPath (diagrams.js
  // starting mmdc) runs it.
  if (first?.endsWith('.js')) {
    const file = resolve(first)
    process.argv = [process.execPath, file, ...args]
    await import(pathToFileURL(file).href)
    return
  }
  const { run } = await import('../bin/cli.js')
  await run(process.argv.slice(2), {
    name: 'specboard',
    root: process.cwd(),
    home: join(LIB, 'specboard'),
    books: join(LIB, 'books'),
    version,
    app: {
      bundle: async () => Buffer.from(getAsset('app.js')),
      client: async (name) => Buffer.from(getAsset(name)),
      mmdc: join(LIB, 'books', 'node_modules', '@mermaid-js', 'mermaid-cli', 'src', 'cli.js'),
      options: {
        check: { antora: [process.execPath, 'build'] },
        preview: { worker: (workerData) => new Worker(getAsset('diagram-worker.js', 'utf8'), { eval: true, workerData }) },
      },
    },
  })
}

main().catch((err) => {
  console.error(`specboard: ${err.stack || err}`)
  process.exit(2)
})
