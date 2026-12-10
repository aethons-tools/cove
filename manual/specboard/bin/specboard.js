#!/usr/bin/env node
// specboard: the spec whiteboard's command line (just specboard).
//
//   specboard --to <target> [--port 4410] [--session <name>]  serve every open topic
//   specboard new <topic> --title <title> [--to <target>]      open a topic
//   specboard pending                          print what waits; exit 1 if nothing, 2 on error
//   specboard seen <topic> [<n>]               mark the topic's comments up to n seen
//   specboard reply <topic> <id> <text>        reply to a comment as the session
//   specboard resolve <topic> <id>             resolve a comment
//   specboard tidy <topic> [--done | --abort]  pause checkpoints to squash; push the result
//
// --root names the repository (default: the one this file is in).
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'
import { parseArgs } from 'node:util'
import * as checkpoints from '../src/checkpoints.js'
import * as comments from '../src/comments.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'

const usage = `usage: just specboard --to <target> [--port 4410] [--session <name>]
       just specboard new <topic> --title <title> [--to <target>]
       just specboard pending
       just specboard seen <topic> [<n>]
       just specboard reply <topic> <id> <text>
       just specboard resolve <topic> <id>
       just specboard tidy <topic> [--done | --abort]`

function fail (msg) {
  console.error(msg)
  process.exit(2)
}

const { values, positionals } = parseArgs({
  allowPositionals: true,
  options: {
    to: { type: 'string' },
    port: { type: 'string', default: '4410' },
    title: { type: 'string' },
    session: { type: 'string', default: 'session' },
    done: { type: 'boolean' },
    abort: { type: 'boolean' },
    root: { type: 'string', default: resolve(dirname(fileURLToPath(import.meta.url)), '../../..') },
  },
})
const root = resolve(values.root)
// standards/extensions/internal-blocks.js finds @asciidoctor/core from the
// current directory: run in this package, so it finds the one the preview's
// Antora loader uses, whatever directory the command started in.
process.chdir(resolve(dirname(fileURLToPath(import.meta.url)), '..'))
const [cmd, ...args] = positionals

try {
  switch (cmd) {
    case undefined: {
      if (!values.to) fail(usage)
      const port = Number(values.port)
      if (!Number.isInteger(port) || port < 0) fail(`--port ${values.port}: not a port`)
      await topics.reopenAll(root)
      // Without origin the server still starts; comments come back later.
      for (const { topic } of await topics.list(root)) {
        await checkpoints.restore(root, topic).catch((err) => console.warn(`specboard: restoring ${topic}'s comments: ${err.message}`))
      }
      const app = await createApp({ root, to: values.to, session: values.session })
      // --port 0 takes any free port (the tests).
      const server = await app.listen(port)
      // Write what the editors typed in the last moments before stopping.
      for (const sig of ['SIGINT', 'SIGTERM']) {
        process.once(sig, () => {
          server.close()
          app.cosync.close().finally(() => process.exit(0))
        })
      }
      console.log(`specboard: serving ${(await topics.list(root)).length} open topics on http://127.0.0.1:${server.address().port}/ (posting to ${values.to})`)
      break
    }
    case 'new': {
      if (args.length !== 1 || !values.title) fail(usage)
      const t = await topics.open(root, { topic: args[0], title: values.title, to: values.to ?? null })
      if (t.reopened) await checkpoints.restore(root, t.topic)
      console.log(`specboard: ${t.reopened ? 'reopened' : 'opened'} ${t.topic} on ${t.branch} in ${topics.worktree(root, t.topic)}`)
      break
    }
    case 'pending': {
      const lines = [...await comments.pending(root), ...await checkpoints.pending(root)]
      if (!lines.length) process.exit(1)
      console.log(lines.join('\n'))
      break
    }
    case 'seen': {
      if (args.length < 1 || args.length > 2 || (args[1] !== undefined && !/^\d+$/.test(args[1]))) fail(usage)
      const out = await comments.seen(root, args[0], args[1] === undefined ? undefined : Number(args[1]))
      console.log(`specboard: ${args[0]}'s comments up to ${out.n} are seen, at ${out.commit.slice(0, 12)}`)
      break
    }
    case 'reply': {
      if (args.length < 3) fail(usage)
      const [topic, id, ...words] = args
      await checkpoints.call(root, `/api/topics/${encodeURIComponent(topic)}/comments/${encodeURIComponent(id)}/replies`, { body: { text: words.join(' ') } })
      console.log(`specboard: replied to ${topic} ${id}`)
      break
    }
    case 'resolve': {
      if (args.length !== 2) fail(usage)
      await checkpoints.call(root, `/api/topics/${encodeURIComponent(args[0])}/comments/${encodeURIComponent(args[1])}/resolve`)
      console.log(`specboard: resolved ${args[0]} ${args[1]}`)
      break
    }
    case 'tidy': {
      if (args.length !== 1 || (values.done && values.abort)) fail(usage)
      const topic = encodeURIComponent(args[0])
      if (values.done) {
        const out = await checkpoints.call(root, `/api/topics/${topic}/tidy/done`)
        console.log(`specboard: pushed ${args[0]} at ${out.head.slice(0, 7)}; checkpoints resume`)
      } else if (values.abort) {
        const out = await checkpoints.call(root, `/api/topics/${topic}/tidy/abort`)
        console.log(`specboard: ${args[0]} is back at ${out.head.slice(0, 7)}; checkpoints resume`)
      } else {
        const out = await checkpoints.call(root, `/api/topics/${topic}/tidy`)
        console.log(`specboard: committed what was pending; checkpoints of ${args[0]} are paused.
Squash its commits with git reset --soft and git commit only (a checkout shows in the open editors),
changing no text and keeping who edited:
  cd ${quote(out.worktree)} && git reset --soft ${out.base.slice(0, 12)} && git commit -m '<title>'${out.editedBy.map((n) => ` --trailer ${quote(`Edited-by: ${n}`)}`).join('')}
then run: just specboard tidy ${args[0]} --done   (or --abort to put back ${out.head.slice(0, 7)})`)
      }
      break
    }
    default:
      fail(usage)
  }
} catch (err) {
  console.error(`specboard: ${err.message}`)
  process.exit(2)
}

// quote makes s one word for a POSIX shell.
function quote (s) {
  return `'${s.replaceAll("'", "'\\''")}'`
}
