import { NestedLexicalEditor, type DirectiveEditorProps } from "@mdxeditor/editor";

// TeamOnlyBlock is team-only content (`:::internal`, or `:internal[…]` in a
// line) in a frame labeled Team only, its blocks edited in place in a nested
// editor, as MDXEditor's admonitions are (books-view.md, "Editing").
export function TeamOnlyBlock({ mdastNode }: DirectiveEditorProps) {
  const block = mdastNode.type === "containerDirective";
  const nested = (
    <NestedLexicalEditor<typeof mdastNode>
      block={block}
      getContent={(node) => node.children as never}
      getUpdatedMdastNode={(node, children) => ({ ...node, children } as never)}
    />
  );
  if (!block) return <span className="book-team-only-inline" title="Team only">{nested}</span>;
  return (
    <div className="book-team-only">
      <span className="book-team-only-label" contentEditable={false}>Team only</span>
      {nested}
    </div>
  );
}
