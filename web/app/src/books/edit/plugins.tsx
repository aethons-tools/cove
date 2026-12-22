import { Textarea } from "@mantine/core";
import * as mdx from "@mdxeditor/editor";
import { unified } from "unified";
import { remarkDefinitionList } from "remark-definition-list";
import type { MdNode } from "../render/tree";
import { DIRECTIVES, LINKS, TABLES, lockedKind } from "./markdown";
import { LockedBlock } from "./LockedBlock";
import { TeamOnlyBlock } from "./TeamOnlyBlock";

// The page editor's MDXEditor plugins: the ones web/app/scripts/books-roundtrip.ts
// round-trips the books with (manual-mdxeditor.md), and the toolbar.

// Source is the Markdown the editor is loading: the locked blocks keep their
// part of it as it is. Set it before the editor loads another.
export class Source {
  constructor(private text: string) {}
  get = () => this.text;
  set = (text: string) => { this.text = text; };
}

const defList = (() => {
  const p = unified().use(remarkDefinitionList);
  p.freeze();
  return p.data() as { micromarkExtensions: unknown[]; fromMarkdownExtensions: unknown[] };
})();

type Position = { start: { offset?: number }; end: { offset?: number } };

// lockedPlugin parses definition lists as the book build does, and makes
// each block lockedKind names a `locked` directive node that holds the
// block's Markdown and writes it back as it is.
const lockedPlugin = mdx.realmPlugin<{ source: Source }>({
  init(realm, params) {
    realm.pubIn({
      [mdx.addSyntaxExtension$]: defList.micromarkExtensions,
      [mdx.addMdastExtension$]: defList.fromMarkdownExtensions,
      [mdx.addImportVisitor$]: {
        priority: 100,
        testNode: (node: MdNode) => lockedKind(node) !== undefined,
        visitNode({ mdastNode, lexicalParent }: { mdastNode: { position: Position }; lexicalParent: { append: (n: unknown) => void } }) {
          const at = mdastNode.position;
          const text = params!.source.get().slice(at.start.offset, at.end.offset).trimEnd();
          lexicalParent.append(mdx.$createDirectiveNode({
            type: "leafDirective", name: "locked", attributes: {}, children: [], data: { source: text },
          } as never));
        },
      },
      [mdx.addExportVisitor$]: {
        priority: 100,
        testLexicalNode: (node: unknown) => mdx.$isDirectiveNode(node as never) &&
          (node as mdx.DirectiveNode).getMdastNode().name === "locked",
        visitLexicalNode({ actions, mdastParent, lexicalNode }: {
          actions: { appendToParent: (p: unknown, n: unknown) => void }; mdastParent: unknown; lexicalNode: mdx.DirectiveNode;
        }) {
          actions.appendToParent(mdastParent, { type: "html", value: (lexicalNode.getMdastNode().data as { source: string }).source });
        },
      },
    } as never);
  },
});

const directive = (name: string, Editor: mdx.DirectiveDescriptor["Editor"], hasChildren: boolean): mdx.DirectiveDescriptor =>
  ({ name, testNode: (node) => node.name === name, attributes: [], hasChildren, Editor });

// CodeEditor edits a code block's text in a plain text area: its language
// stays as it is.
function CodeEditor({ code, language }: mdx.CodeBlockEditorProps) {
  const cb = mdx.useCodeBlockEditorContext();
  return (
    <div className="book-code" contentEditable={false}>
      {language && <span className="book-code-lang">{language}</span>}
      <Textarea autosize minRows={1} ff="monospace" size="xs" aria-label="Code" defaultValue={code}
        onChange={(e) => cb.setCode(e.currentTarget.value)} />
    </div>
  );
}

function Toolbar() {
  return (
    <>
      <mdx.UndoRedo />
      <mdx.Separator />
      <mdx.BoldItalicUnderlineToggles options={["Bold", "Italic"]} />
      <mdx.CodeToggle />
      <mdx.Separator />
      <mdx.BlockTypeSelect />
      <mdx.ListsToggle options={["bullet", "number"]} />
      <mdx.Separator />
      <mdx.CreateLink />
      <mdx.InsertTable />
      <mdx.InsertImage />
      <mdx.InsertCodeBlock />
      <mdx.InsertThematicBreak />
    </>
  );
}

// plugins is the page editor's plugins: images added from the toolbar go
// through addImage, and an image shows from the URL previewImage gives.
export function plugins(source: Source, addImage: (file: File) => Promise<string>, previewImage: (src: string) => Promise<string>) {
  return [
    mdx.headingsPlugin(), mdx.listsPlugin(), mdx.quotePlugin(), mdx.linkPlugin(LINKS), mdx.linkDialogPlugin(),
    mdx.imagePlugin({ imageUploadHandler: addImage, imagePreviewHandler: previewImage, disableImageResize: true, allowSetImageDimensions: false }),
    mdx.tablePlugin(TABLES), mdx.thematicBreakPlugin(),
    mdx.codeBlockPlugin({ codeBlockEditorDescriptors: [{ priority: 0, match: () => true, Editor: CodeEditor }] }),
    mdx.directivesPlugin({
      directiveDescriptors: [
        directive("locked", LockedBlock, false),
        // `:::note` is edited as MDXEditor's generic directive.
        directive("note", mdx.GenericDirectiveEditor, true),
        directive("internal", TeamOnlyBlock, true),
      ],
      ...DIRECTIVES,
    }),
    lockedPlugin({ source }),
    mdx.toolbarPlugin({ toolbarContents: Toolbar }),
  ];
}
