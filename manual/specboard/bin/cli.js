// The spec whiteboard's commands, for both of its entries: bin/specboard.js
// (`just specboard`, from source) and sea/main.js (bin/specboard, the
// executable `just specboard-dist` builds).
//
//   specboard --to <target> [--port 4410] [--session <name>]  serve every open topic
//   specboard new <topic> --title <title> [--change <id>] [--to <target>]  open a topic
//   specboard pending                          print what waits; exit 1 if nothing, 2 on error
//   specboard seen <topic> [<n>]               mark the topic's comments up to n seen
//   specboard reply <topic> <id> <text>        reply to a comment as the session
//   specboard resolve <topic> <id>             resolve a comment
//   specboard tidy <topic> [--done | --abort]  pause checkpoints to squash; push the result
//   specboard build <playbook> [<option>...]   the books' build: Antora's generate
//   specboard --version                        its version, Antora's and mermaid-cli's
//
// --root names the repository (default: the entry's root).
import { existsSync, readFileSync } from 'node:fs'
import Module from 'node:module'
import { join, resolve } from 'node:path'
import { parseArgs } from 'node:util'
import * as checkpoints from '../src/checkpoints.js'
import * as comments from '../src/comments.js'
import { createApp } from '../src/server.js'
import * as topics from '../src/topics.js'

function fail (msg) {
  console.error(msg)
  process.exit(2)
}

// run runs the command in argv. name is the command's name in its usage;
// root is the default --root; home is the folder it runs in, whose
// node_modules holds the server's packages; books is the folder whose
// node_modules holds the books' build (Antora and mermaid-cli); version is
// the whiteboard's; app holds more of createApp's options.
export async function run (argv, { name, root: defaultRoot, home, books, version, app: appOptions = {} }) {
  const usage = `usage: ${name} --to <target> [--port 4410] [--session <name>]
       ${name} new <topic> --title <title> [--change <id>] [--to <target>]
       ${name} pending
       ${name} seen <topic> [<n>]
       ${name} reply <topic> <id> <text>
       ${name} resolve <topic> <id>
       ${name} tidy <topic> [--done | --abort]
       ${name} build <playbook> [<antora option>...]
       ${name} --version`

  const installed = () => {
    if (!existsSync(join(books, 'node_modules'))) fail(`specboard: no ${join(books, 'node_modules')}: the books' build is not installed`)
  }
  // build's options are Antora's: they pass through unparsed.
  if (argv[0] === 'build') {
    installed()
    if (argv.length < 2) fail(usage)
    return build(books, argv.slice(1))
  }
  const { values, positionals } = parseArgs({
    args: argv,
    allowPositionals: true,
    options: {
      to: { type: 'string' },
      port: { type: 'string', default: '4410' },
      title: { type: 'string' },
      change: { type: 'string' },
      session: { type: 'string', default: 'session' },
      done: { type: 'boolean' },
      abort: { type: 'boolean' },
      version: { type: 'boolean' },
      root: { type: 'string', default: defaultRoot },
    },
  })
  if (values.version) {
    installed()
    // mermaid-cli exports only its main module: its package.json is read by path.
    const pkg = (p) => JSON.parse(readFileSync(join(books, 'node_modules', p, 'package.json'), 'utf8')).version
    console.log(`specboard ${version}\nantora ${pkg('antora')}\n@mermaid-js/mermaid-cli ${pkg('@mermaid-js/mermaid-cli')}`)
    return
  }
  const root = resolve(values.root)
  // standards/extensions/internal-blocks.js finds @asciidoctor/core from the
  // current directory: run in home, so it finds the one the preview's
  // Antora loader uses, whatever directory the command started in.
  process.chdir(home)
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
        const app = await createApp({ ...appOptions, root, to: values.to, session: values.session })
        // --port 0 takes any free port (the tests).
        const server = await app.listen(port)
        // Write what the editors typed in the last moments before stopping.
        // A signal can come twice (bin/specboard passes on one sent to its
        // process group, which got it too): the repeat waits for the first.
        let stopping = false
        for (const sig of ['SIGINT', 'SIGTERM']) {
          process.on(sig, () => {
            if (stopping) return
            stopping = true
            server.close()
            app.cosync.close().finally(() => process.exit(0))
          })
        }
        console.log(`specboard: serving ${(await topics.list(root)).length} open topics on http://127.0.0.1:${server.address().port}/ (posting to ${values.to})`)
        break
      }
      case 'new': {
        if (args.length !== 1 || !values.title) fail(usage)
        const t = await topics.open(root, { topic: args[0], title: values.title, change: values.change ?? null, to: values.to ?? null })
        if (t.reopened) await checkpoints.restore(root, t.topic)
        console.log(`specboard: ${t.reopened ? 'reopened' : 'opened'} ${t.topic} (change ${t.change}) on ${t.branch} in ${topics.worktree(root, t.topic)}`)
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
then run: ${name} tidy ${args[0]} --done   (or --abort to put back ${out.head.slice(0, 7)})`)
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
}

// build runs `antora generate <args>` from books' node_modules, as
// `node <books>/node_modules/.bin/antora generate <args>` would: Antora's
// command is the main module, so an extension that finds a package from
// require.main (internal-blocks.js) finds the books' own. Antora exits
// when it is done.
function build (books, args) {
  const bin = join(books, 'node_modules', 'antora', 'bin', 'antora')
  process.argv = [process.execPath, bin, 'generate', ...args]
  const main = new Module(bin, null)
  process.mainModule = main
  main.load(bin)
}

// quote makes s one word for a POSIX shell.
function quote (s) {
  return `'${s.replaceAll("'", "'\\''")}'`
}
