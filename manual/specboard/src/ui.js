// UI: the team site's styles for the preview, read from the books' UI bundle
// (manual/build/ui-spring.zip, which scripts/manual-ui.sh fetches and
// verifies) and the shared supplemental CSS in standards/ui/.
import { existsSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { inflateRawSync } from 'node:zlib'

// unzip returns a zip's files as a Map of path → Buffer.
export function unzip (buf) {
  const files = new Map()
  let end = buf.length - 22
  while (end >= 0 && buf.readUInt32LE(end) !== 0x06054b50) end--
  if (end < 0) throw new Error('not a zip file')
  let at = buf.readUInt32LE(end + 16)
  const count = buf.readUInt16LE(end + 10)
  for (let i = 0; i < count; i++) {
    if (buf.readUInt32LE(at) !== 0x02014b50) throw new Error('a broken zip directory')
    const method = buf.readUInt16LE(at + 10)
    const size = buf.readUInt32LE(at + 20)
    const nameLen = buf.readUInt16LE(at + 28)
    const extraLen = buf.readUInt16LE(at + 30)
    const commentLen = buf.readUInt16LE(at + 32)
    const local = buf.readUInt32LE(at + 42)
    const name = buf.toString('utf8', at + 46, at + 46 + nameLen)
    at += 46 + nameLen + extraLen + commentLen
    if (name.endsWith('/')) continue
    const start = local + 30 + buf.readUInt16LE(local + 26) + buf.readUInt16LE(local + 28)
    const data = buf.subarray(start, start + size)
    files.set(name, method === 8 ? inflateRawSync(data) : Buffer.from(data))
  }
  return files
}

// load returns the files the preview's frame uses, by URL path under /ui/:
// the bundle's css/, font/ and img/, and css/book.css (standards/ui). With no
// bundle yet, the preview has only book.css, and log says how to fetch it.
export function load (root, log = console.warn) {
  const files = new Map()
  const zip = join(root, 'manual', 'build', 'ui-spring.zip')
  if (existsSync(zip)) {
    for (const [name, data] of unzip(readFileSync(zip))) {
      if (/^(css|font|img)\//.test(name)) files.set(name, data)
    }
  } else {
    log(`specboard: no ${zip}, so the preview lacks the site's styles; run scripts/manual-ui.sh`)
  }
  const book = join(root, 'standards', 'ui', 'supplemental', 'css', 'book.css')
  if (existsSync(book)) files.set('css/book.css', readFileSync(book))
  return files
}
