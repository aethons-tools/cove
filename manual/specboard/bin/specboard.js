#!/usr/bin/env node
// specboard: the spec whiteboard's command line from source (just specboard);
// its commands are in cli.js. The repository is the one this file is in, and
// the books' build is manual/'s.
import { readFileSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { run } from './cli.js'

const home = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const root = resolve(home, '../..')
await run(process.argv.slice(2), {
  name: 'just specboard',
  root,
  home,
  books: resolve(root, 'manual'),
  version: JSON.parse(readFileSync(resolve(home, 'package.json'), 'utf8')).version,
})
