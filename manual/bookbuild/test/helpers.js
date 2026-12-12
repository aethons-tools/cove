// Test helpers: a small book in a temporary folder.
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

export const FIXTURE = fileURLToPath(new URL('fixture', import.meta.url))

// The temporary folders book() made, removed when the tests exit.
const made = []
process.on('exit', () => {
  for (const dir of made) fs.rmSync(dir, { recursive: true, force: true })
})

// book writes files ({path: text}) and a book.yml, unless files has one, into
// a new temporary folder, and returns its path.
export function book (files) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'bookbuild-'))
  made.push(dir)
  const all = { 'book.yml': 'name: test\ntitle: Test book\n', ...files }
  for (const [p, text] of Object.entries(all)) {
    fs.mkdirSync(path.dirname(path.join(dir, p)), { recursive: true })
    fs.writeFileSync(path.join(dir, p), text)
  }
  return dir
}

// page returns a page's text with front matter and a title.
export const page = (body, { front = '', title = 'A page' } = {}) => `---\n${front}---\n# ${title}\n\n${body}\n`
