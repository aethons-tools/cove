// git runs git in a directory and returns its trimmed stdout; a failure
// throws with git's stderr.
import { execFile } from 'node:child_process'
import { promisify } from 'node:util'

const run = promisify(execFile)

export async function git (cwd, ...args) {
  try {
    const { stdout } = await run('git', args, { cwd, maxBuffer: 64 << 20 })
    return stdout.trim()
  } catch (err) {
    throw new Error(`git ${args.join(' ')}: ${(err.stderr || err.message).trim()}`)
  }
}

// ok is whether the git command succeeds.
export async function ok (cwd, ...args) {
  try {
    await run('git', args, { cwd })
    return true
  } catch {
    return false
  }
}
