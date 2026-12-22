import { Button, Group, Text, Textarea } from "@mantine/core";
import { lexical, type DirectiveEditorProps } from "@mdxeditor/editor";
import { useContext, useMemo, useState } from "react";
import { BookPage } from "../BookPage";
import { place } from "../render/apply";
import { findAnchors } from "../render/model";
import { EditorContext } from "./context";

// LockedBlock is a block the page editor locks (markdown.ts lockedKind), drawn
// as the view draws it, with its Markdown kept as it is
// (books-view.md, "Editing"): a definition list or a diagram has Edit
// source, which opens its Markdown in a code editor; a block with another
// open request's anchor is drawn with that request's change marked, and has
// Write after.
export function LockedBlock({ mdastNode, lexicalNode, parentEditor }: DirectiveEditorProps) {
  const ctx = useContext(EditorContext)!;
  const source = (mdastNode.data as { source: string }).source;
  const others = useMemo(() => [...new Set(findAnchors(source).map((a) => a.req))].filter((r) => r !== ctx.self), [source, ctx.self]);
  const [open, setOpen] = useState(false);
  const shown = useMemo(() => others.reduce((t, r) => (ctx.requests.has(r) ? place(t, ctx.requests.get(r)!) : t), source), [others, source, ctx.requests]);
  const render = useMemo(() => ({ ...ctx.render, overlay: { titles: ctx.titles } }), [ctx.render, ctx.titles]);
  const setSource = (text: string) => parentEditor.update(() => {
    (lexical.$getNodeByKey(lexicalNode.getKey()) as typeof lexicalNode | null)?.setMdastNode({ ...mdastNode, data: { source: text } } as never);
  });
  const refused = ctx.refused?.anchor && others.includes(ctx.refused.anchor.req) &&
    findAnchors(source).some((a) => a.req === ctx.refused!.anchor!.req && a.id === ctx.refused!.anchor!.slot) ? ctx.refused.message : undefined;
  return (
    <div className={`book-locked${others.length ? " book-locked-other" : ""}`} contentEditable={false} data-refused={refused ? "" : undefined}>
      <span className="book-locked-label">{others.length ? `${others.join(", ")} changes this · locked` : "Locked"}</span>
      {open
        ? <Textarea autosize minRows={3} className="book-locked-source" aria-label="Markdown source" value={source} onChange={(e) => setSource(e.currentTarget.value)} />
        : <BookPage text={shown} context={render} />}
      <Group gap={6} mt={6}>
        {others.length
          ? others.map((r) => (
            <Button key={r} size="compact-xs" variant="default" disabled={ctx.busy} onClick={() => ctx.writeAfter(r)}
              title={`Add ${r} to this request's after, so its text is in the page`}>Write after</Button>
          ))
          : <Button size="compact-xs" variant="default" onClick={() => setOpen(!open)}>{open ? "Done" : "Edit source"}</Button>}
      </Group>
      {refused && <Text size="xs" c="red" role="alert" mt={4}>{refused}</Text>}
    </div>
  );
}
