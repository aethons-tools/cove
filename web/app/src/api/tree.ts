// The block model's JSON (internal/books/tree), as the Jam app reads and
// writes it (books-tree.md; books-edits.md, "The edit ops"). The names and
// keys are the Go types' json tags; types.ts imports these through tygo.yaml.

/** A ProseMirror JSON node. A block's `attrs.id` is its id; a marked page
 * also has `attrs.change` and `attrs.req`. */
export interface TreeNode {
  type: string;
  attrs?: Record<string, unknown>;
  content?: TreeNode[];
  /** text nodes only */
  text?: string;
  /** text nodes only */
  marks?: TreeMark[];
}

export interface TreeMark {
  type: string;
  attrs?: Record<string, unknown>;
}

/** A front-matter key and its value as raw YAML. */
export interface TreeField {
  key: string;
  value: string;
}

export interface TreePage {
  /** "p…" */
  id: string;
  /** the book's folder */
  book: string;
  /** under the book, with .md */
  path: string;
  label: string;
  title: string;
  front?: TreeField[];
  /** type "doc" */
  doc: TreeNode;
}

/** An entry of a book's nav, by page id or outside URL. */
export interface TreeNavItem {
  /** "n…", which Jam gives an entry with none */
  id?: string;
  page?: string;
  url?: string;
  title?: string;
  children?: TreeNavItem[];
}

/** One change to a page tree. */
export interface TreeEdit {
  /** insert | delete | move | text | attrs | add-page | remove-page | move-page | front | add-file | nav */
  op: string;
  page?: string;
  book?: string;
  node?: string;
  parent?: string;
  after?: string;
  content?: TreeNode;
  was?: TreeNode[];
  now?: TreeNode[];
  attrs?: Record<string, unknown>;
  base?: string;
  path?: string;
  label?: string;
  field?: string;
  value?: string;
  /** add-file: base64 */
  data?: string;
  nav?: TreeNavItem[];
}

/** One line of a request's change list. */
export interface TreeChange {
  page: string;
  node?: string;
  /** added | removed | changed | moved | new-page | removed-page | renamed-page | front | nav */
  kind: string;
  line: string;
}
