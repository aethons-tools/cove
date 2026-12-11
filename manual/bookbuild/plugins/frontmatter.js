// frontmatter.js: checks a page's front matter (markdown-books.adoc, "Front
// matter"): there is one, it is a YAML mapping, and each field is one the
// books know, of its type. A `conventions` entry must be a section of the
// Conventions area's page, when the book has one. Sets file.data.front.
import YAML from 'yaml'
import { error, outline } from '../lib/tree.js'

const string = (v) => typeof v === 'string' && v.trim() !== ''
const FIELDS = {
  id: [string, 'a page id'],
  conventions: [(v) => Array.isArray(v) && v.every(string), 'a list of Conventions anchors'],
  summary: [string, 'text'],
  read_when: [string, 'text'],
  owns: [string, 'text'],
  prereqs: [string, 'text'],
  tier: [string, 'text'],
  updated: [string, 'a date'],
  internal: [(v) => typeof v === 'boolean', 'true or false'],
  normative: [(v) => typeof v === 'boolean', 'true or false'],
  change: [(v) => typeof v === 'string' && /^[A-Z][A-Z0-9]*-\d+$/.test(v), 'an issue key, such as COV-508']
}
const CONVENTIONS = 'conventions/index.md'

export default function frontmatter ({ catalog }) {
  return (tree, file) => {
    file.data.front = {}
    const node = tree.children[0]
    if (node?.type !== 'yaml') return error(file, { line: 1, column: 1 }, 'the page has no front matter')
    const doc = YAML.parseDocument(node.value)
    // The YAML's first line is the line after the opening `---`.
    const at = (line) => ({ line: node.position.start.line + line, column: 1 })
    if (doc.errors.length) {
      for (const e of doc.errors) error(file, at(e.linePos?.[0]?.line ?? 0), `the front matter isn't valid YAML: ${e.message.split('\n')[0]}`)
      return
    }
    const front = doc.toJS() ?? {}
    if (typeof front !== 'object' || Array.isArray(front)) return error(file, node, 'the front matter isn\'t a mapping of fields')
    file.data.front = front
    const lines = node.value.split('\n')
    const lineOf = (field) => at(lines.findIndex((l) => l.startsWith(`${field}:`)) + 1)
    for (const [field, value] of Object.entries(front)) {
      const known = FIELDS[field]
      if (!known) error(file, lineOf(field), `unknown front matter field "${field}"`)
      else if (!known[0](value)) error(file, lineOf(field), `front matter field "${field}" must be ${known[1]}`)
    }
    const anchors = outline(catalog, CONVENTIONS, 'team')?.slugs
    if (!anchors || !Array.isArray(front.conventions)) return
    for (const c of front.conventions) {
      if (!anchors.has(c)) error(file, lineOf('conventions'), `convention "${c}" isn't a section of ${CONVENTIONS}`)
    }
  }
}
