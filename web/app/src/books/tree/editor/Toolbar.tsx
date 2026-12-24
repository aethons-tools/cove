import { Button, Group, Popover, Select, TextInput } from "@mantine/core";
import { setBlockType, toggleMark, wrapIn } from "prosemirror-commands";
import { redo, undo } from "prosemirror-history";
import type { MarkType, NodeType } from "prosemirror-model";
import { wrapInList } from "prosemirror-schema-list";
import type { Command, EditorState } from "prosemirror-state";
import { addColumnAfter, addRowAfter, deleteColumn, deleteRow } from "prosemirror-tables";
import type { EditorView } from "prosemirror-view";
import { useRef, useState, type ReactNode } from "react";
import type { TreePageEntry } from "../../../api/types";
import { schema } from "./schema";


const { nodes, marks } = schema;

// Btn is one toolbar button: one command. It keeps the editor's focus on a
// mouse press, and is disabled when the command doesn't apply.
function Btn({ view, state, name, label, cmd, always }: {
  view: EditorView; state: EditorState; name: string; label?: ReactNode; cmd: Command; always?: boolean;
}): ReactNode {
  return (
    <Button size="compact-xs" variant="subtle" aria-label={name} title={name}
      disabled={!always && !cmd(state)}
      onMouseDown={(e) => e.preventDefault()}
      onClick={() => { cmd(view.state, view.dispatch, view); view.focus(); }}>
      {label ?? name}
    </Button>
  );
}

function Link({ view, pages }: { view: EditorView; pages: TreePageEntry[] }): ReactNode {
  const [open, setOpen] = useState(false);
  const [page, setPage] = useState<string | null>(null);
  const [url, setUrl] = useState("");
  const href = page ? `page:${page}` : url.trim();
  const apply = () => {
    if (href === "") return;
    const { from, to, empty } = view.state.selection;
    if (empty) return;
    view.dispatch(view.state.tr.removeMark(from, to, marks.link!).addMark(from, to, marks.link!.create({ href })));
    setOpen(false);
    setPage(null);
    setUrl("");
    view.focus();
  };
  return (
    <Popover opened={open} onChange={setOpen} withinPortal={false} position="bottom-start">
      <Popover.Target>
        <Button size="compact-xs" variant="subtle" aria-label="Link" title="Link"
          onMouseDown={(e) => e.preventDefault()} onClick={() => setOpen((o) => !o)}>Link</Button>
      </Popover.Target>
      <Popover.Dropdown>
        <Select label="Page" size="xs" searchable clearable value={page} onChange={setPage}
          data={pages.map((p) => ({ value: p.id, label: p.title || p.path }))} />
        <TextInput label="Or a URL" size="xs" value={url} onChange={(e) => setUrl(e.currentTarget.value)} disabled={page !== null} />
        <Button size="compact-xs" mt="xs" onClick={apply} disabled={href === ""}>Apply link</Button>
      </Popover.Dropdown>
    </Popover>
  );
}

// insertBlock puts a block after the one the selection is in.
function insertBlock(view: EditorView, node: ReturnType<NodeType["create"]>) {
  const { $to } = view.state.selection;
  const at = $to.depth > 0 ? $to.after(1) : $to.pos;
  view.dispatch(view.state.tr.insert(at, node).scrollIntoView());
  view.focus();
}

const table: Command = (state, dispatch) => {
  const { table, table_row, table_header, table_cell } = nodes;
  if (!dispatch) return true;
  const row = (cell: NodeType) => table_row!.create(null, [cell.create(), cell.create()]);
  const { $to } = state.selection;
  const at = $to.depth > 0 ? $to.after(1) : $to.pos;
  dispatch(state.tr.insert(at, table!.create(null, [row(table_header!), row(table_cell!)])).scrollIntoView());
  return true;
};

// blockType is setBlockType that keeps each block's id, so turning a paragraph
// into a heading is a change to the block, not a delete and an insert.
function blockType(type: NodeType, attrs: Record<string, unknown> = {}): Command {
  return (state, dispatch) => {
    if (!setBlockType(type, attrs)(state)) return false;
    if (dispatch) {
      const { from, to } = state.selection;
      dispatch(state.tr.setBlockType(from, to, type, (n) => ({ ...attrs, id: n.attrs.id ?? "" })).scrollIntoView());
    }
    return true;
  };
}

const mark = (t: MarkType) => toggleMark(t);

export function Toolbar({ view, state, pages, addImage }: {
  view: EditorView; state: EditorState; pages: TreePageEntry[]; addImage: (file: File) => Promise<string>;
}): ReactNode {
  const file = useRef<HTMLInputElement>(null);
  const b = (name: string, cmd: Command, label?: ReactNode, always = true) =>
    <Btn key={name} view={view} state={state} name={name} label={label} cmd={cmd} always={always} />;
  const onFile = async (f: File | undefined) => {
    if (!f) return;
    const src = await addImage(f);
    insertBlock(view, nodes.image!.create({ src }));
  };
  return (
    <Group gap={2} className="book-toolbar" role="toolbar" aria-label="Formatting">
      {b("Paragraph", blockType(nodes.paragraph!))}
      {[1, 2, 3].map((level) => b(`Heading ${level}`, blockType(nodes.heading!, { level }), `H${level}`))}
      {b("Bold", mark(marks.strong!), "B")}
      {b("Italic", mark(marks.em!), "I")}
      {b("Code", mark(marks.code!), "</>")}
      {b("Team only", mark(marks.internal_phrase!))}
      <Link view={view} pages={pages} />
      {b("Bullet list", wrapInList(nodes.bullet_list!), "List")}
      {b("Numbered list", wrapInList(nodes.ordered_list!), "1. List")}
      {b("Note", wrapIn(nodes.note!))}
      {b("Team-only block", wrapIn(nodes.internal!))}
      {b("Table", table)}
      {b("Add row after", addRowAfter, "+ Row", false)}
      {b("Delete row", deleteRow, "- Row", false)}
      {b("Add column after", addColumnAfter, "+ Col", false)}
      {b("Delete column", deleteColumn, "- Col", false)}
      <Button size="compact-xs" variant="subtle" aria-label="Image" title="Image"
        onMouseDown={(e) => e.preventDefault()} onClick={() => file.current?.click()}>Image</Button>
      <input ref={file} type="file" accept="image/*" hidden aria-hidden tabIndex={-1} data-testid="image-file"
        onChange={(e) => { const f = e.currentTarget.files?.[0]; e.currentTarget.value = ""; void onFile(f); }} />
      {b("Undo", undo)}
      {b("Redo", redo)}
    </Group>
  );
}
