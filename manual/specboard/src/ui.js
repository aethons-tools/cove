// UI: the books' styles for the preview: the book build's own style sheet
// and the files beside it (manual/bookbuild/ui/, book.css).
import { readFileSync, readdirSync } from 'node:fs'
import { join } from 'node:path'
import { BOOKBUILD } from './render.js'

// load returns the files the preview's frame uses, by URL path under /ui/:
// the book build's ui/ files under markdown/ (book is that folder). Without
// book.css, log says the preview lacks the books' styles.
export function load (root, log = console.warn, book = join(BOOKBUILD, 'ui')) {
  const files = new Map()
  let names = []
  try {
    names = readdirSync(book, { withFileTypes: true }).filter((e) => e.isFile()).map((e) => e.name)
  } catch {}
  for (const name of names) files.set(`markdown/${name}`, readFileSync(join(book, name)))
  if (!names.includes('book.css')) log(`specboard: no ${join(book, 'book.css')}, so the preview lacks the books' styles`)
  return files
}
