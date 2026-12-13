#!/usr/bin/env node
// requests/cli.js: the request commands from the command line
// (metafore-requests.md in the architecture book, "The commands"), for
// `just request` and the gate. Each command is a module's: apply and remove
// are apply.js's, check is check.js's, overlay is overlay.js's.
//
//   node manual/bookbuild/requests/cli.js apply <id> [--root <dir>]
//   node manual/bookbuild/requests/cli.js remove <id> [--root <dir>]
//   node manual/bookbuild/requests/cli.js check [--json] [--root <dir>]
//   node manual/bookbuild/requests/cli.js overlay <page> (<id>... | --all) [--root <dir>]
//
// --root is the repository (default: the current directory). apply and remove
// print the paths they wrote and deleted; check prints each finding as
// `level: file:line: code: message`, or, with --json, {problems, states};
// overlay prints the page, by its path under metafore/books/ (with or without
// metafore/books/ in front), with the requests applied and their changes
// marked. Each exits 1 when it refuses or fails, saying why (check only on an
// error), and 2 on a bad command line.
import path from 'node:path'
import { parseArgs } from 'node:util'
import { Refusal, apply, remove } from './apply.js'
import { check, failed } from './check.js'
import { overlay } from './overlay.js'
import { model } from './model.js'

const usage = `usage: cli.js apply <id> | remove <id> | check [--json] | overlay <page> (<id>... | --all) [--root <dir>]`

function fail (message, code = 1) {
  console.error(`request: ${message}`)
  process.exit(code)
}

let values, positionals
try {
  ({ values, positionals } = parseArgs({
    allowPositionals: true,
    options: {
      root: { type: 'string' },
      json: { type: 'boolean' },
      all: { type: 'boolean' }
    }
  }))
} catch (err) {
  fail(`${err.message}\n${usage}`, 2)
}
const [command, ...args] = positionals
const root = path.resolve(values.root ?? '.')
const only = (allowed) => {
  for (const k of ['json', 'all']) if (values[k] && !allowed.includes(k)) fail(`${command} takes no --${k}\n${usage}`, 2)
}

switch (command) {
  case 'apply':
  case 'remove': {
    only([])
    if (args.length !== 1) fail(usage, 2)
    let out
    try {
      out = (command === 'apply' ? apply : remove)(root, args[0])
    } catch (err) {
      if (err instanceof Refusal) fail(err.message)
      throw err
    }
    for (const p of out.written) console.log(`wrote ${p}`)
    for (const p of out.deleted) console.log(`deleted ${p}`)
    break
  }
  case 'check': {
    only(['json'])
    if (args.length) fail(usage, 2)
    const findings = check(root)
    if (values.json) {
      const states = Object.fromEntries(model(root).states)
      console.log(JSON.stringify({ problems: findings, states }, null, 2))
    } else {
      for (const f of findings) console.log(`${f.level}: ${f.file}${f.line ? `:${f.line}` : ''}: ${f.code}: ${f.message}`)
      const count = (level) => findings.filter((f) => f.level === level).length
      console.log(`request check: ${count('error')} errors, ${count('decision')} decisions, ${count('info')} notes`)
    }
    process.exitCode = failed(findings) ? 1 : 0
    break
  }
  case 'overlay': {
    only(['all'])
    const [arg, ...ids] = args
    const page = arg?.replace(/^metafore\/books\//, '')
    if (!page || !values.all === !ids.length) fail(usage, 2)
    const o = overlay(root, values.all ? 'all' : ids)
    // Naming a request that can't be applied refuses; All requests leaves it out.
    for (const l of o.left) {
      const why = `${l.req} is left out: ${l.reason}${l.with ? ` (${l.with.join(', ')})` : ''}`
      if (values.all) console.error(`request: ${why}`)
      else fail(`overlay ${page}: refused: ${why}`)
    }
    const text = o.marked.get(page)
    if (text === undefined) fail(`overlay ${page}: no such page with ${values.all ? 'all requests' : ids.join(', ')} applied`)
    process.stdout.write(text)
    break
  }
  default:
    fail(usage, 2)
}
