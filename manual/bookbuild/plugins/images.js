// images.js: resolves each image, and each link to a file such as a clickable
// mockup in attachments/, to a file of the book (markdown-books.adoc, "The
// layout"), and adds it to file.data.files, the files the site publishes for
// the page. An image needs its alt text. A path out of the book (or into a
// folder book.yml excludes) is left as it is, with a warning.
import { error, walk, warning } from '../lib/tree.js'
import { external, resolve } from './links.js'

export default function images ({ catalog, path }) {
  return (tree, file) => {
    file.data.files = new Set()
    walk(tree, (node) => {
      if (node.type === 'image' && !node.alt?.trim()) error(file, node, 'an image needs its alt text')
      if (!['image', 'link', 'definition'].includes(node.type) || node.data?.linked || external(node.url)) return
      const p = node.url.split(/[?#]/)[0]
      if (p === '') return
      const what = node.type === 'image' ? 'image' : 'file'
      const target = resolve(catalog, path, p)
      if (target === undefined) return warning(file, node, `${what} out of the book: ${p}`)
      if (!catalog.files.has(target)) return error(file, node, `${what} that isn't there: ${p}`)
      file.data.files.add(target)
    })
  }
}
