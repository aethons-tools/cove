// blocks.js: reports what the books don't use (markdown-books.adoc), and gives
// the books' blocks their HTML:
//   - raw HTML other than a comment or a table: reported and dropped. A
//     comment is dropped. A table is kept when its tags are a table's and a
//     cell's simple content, with no attributes but `colspan` and `rowspan`
//     (and `href` on a link); Markdown between its lines (a list in a cell)
//     renders as usual;
//   - a directive other than the books' (`:::internal` and `:internal[]`,
//     which internal.js has handled, `:::note`, and `:::change` and
//     `::change`): reported, and rendered as its content;
//   - `:::note` becomes <div class="note">; a `:::change` container or
//     `::change` line that changes.js has left becomes its content, or nothing;
//   - no level-1 heading, or a second one: reported. The first's text is the
//     page's title, file.data.title;
//   - a definition list's description followed at once by another, which is
//     what a term without a blank line before it becomes: a warning.
import { error, text, walk, warning } from '../lib/tree.js'

const DIRECTIVES = {
  containerDirective: new Set(['internal', 'note', 'change']),
  leafDirective: new Set(['change']),
  textDirective: new Set(['internal'])
}
const TABLE_TAGS = new Set(['table', 'caption', 'colgroup', 'col', 'thead', 'tbody', 'tfoot', 'tr', 'th', 'td',
  'p', 'br', 'ul', 'ol', 'li', 'dl', 'dt', 'dd', 'code', 'pre', 'em', 'strong', 'b', 'i', 'a', 'kbd', 'sub', 'sup'])
const ATTRIBUTES = { th: ['colspan', 'rowspan'], td: ['colspan', 'rowspan'], a: ['href'] }
const COMMENTS = /<!--[\s\S]*?-->/g

export default function blocks () {
  return (tree, file) => {
    let title
    let table = 0 // tables open across HTML blocks
    const lines = file.value.split('\n')
    walk(tree, (node, index, parent) => {
      switch (node.type) {
        case 'html': {
          const html = node.value.replace(COMMENTS, '')
          if (html.trim() === '') break
          const opens = (html.match(/<table\b/gi) ?? []).length
          if (table > 0 || /^\s*<table\b/i.test(html)) {
            const bad = tableProblem(html)
            if (!bad) {
              table = Math.max(0, table + opens - (html.match(/<\/table\s*>/gi) ?? []).length)
              node.value = html
              return
            }
            error(file, node, `raw HTML in a table: ${bad}`)
          } else {
            error(file, node, `raw HTML: ${html.trim().split('\n')[0].slice(0, 60)} (only a comment or a table)`)
          }
          break
        }
        case 'containerDirective':
        case 'leafDirective':
        case 'textDirective':
          if (node.data?.hName) return
          if (!DIRECTIVES[node.type].has(node.name)) {
            const source = file.value.slice(node.position.start.offset, node.position.end.offset)
            error(file, node, `unknown directive: ${source.split('\n')[0].slice(0, 60)}`)
            // A text directive is often a colon in prose (`key:value`): keep its text.
            if (node.type === 'textDirective') parent.children[index] = { type: 'text', value: source, position: node.position }
            else parent.children.splice(index, 1, ...node.children)
            return node.type === 'textDirective' ? index + 1 : index
          }
          if (node.name === 'note') {
            node.data = { ...node.data, hName: 'div', hProperties: { className: ['note'] } }
            return
          }
          // An unmarked change: its content, or nothing.
          parent.children.splice(index, 1, ...(node.type === 'containerDirective' ? node.children : []))
          return index
        case 'heading':
          if (node.depth !== 1) return
          if (title === undefined) title = text(node).trim()
          else error(file, node, 'a second level-1 heading: the title is the page\'s only one')
          return
        case 'defList':
          node.children.forEach((child, i) => {
            const next = node.children[i + 1]
            if (child.type !== 'defListDescription' || next?.type !== 'defListDescription') return
            const end = (child.children.at(-1) ?? child).position.end.line
            if (next.position.start.line === end + 1 && !/^\s*:/.test(lines[end - 1])) {
              warning(file, { line: end, column: 1 }, 'this line joins the definition above it: put a blank line before a term')
            }
          })
          return
        default:
          return
      }
      // Dropped HTML.
      parent.children.splice(index, 1)
      return index
    })
    if (title === undefined) error(file, { line: 1, column: 1 }, 'the page has no level-1 heading for its title')
    file.data.title = title
  }
}

// tableProblem returns what isn't allowed in a table's HTML, or undefined.
function tableProblem (html) {
  for (const [, tag, attrs] of html.matchAll(/<\/?([a-zA-Z][\w-]*)([^>]*)>/g)) {
    const name = tag.toLowerCase()
    if (!TABLE_TAGS.has(name)) return `<${name}>`
    for (const [, attr, value] of attrs.matchAll(/([^\s=/]+)(?:\s*=\s*("[^"]*"|'[^']*'|[^\s>]+))?/g)) {
      if (!(ATTRIBUTES[name] ?? []).includes(attr.toLowerCase())) return `the attribute ${attr} on <${name}>`
      if (/^["']?\s*javascript:/i.test(value ?? '')) return `a javascript: URL on <${name}>`
    }
  }
}
