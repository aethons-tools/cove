import { ActionIcon, Button, Group, Menu, Modal, Stack, Text, TextInput } from "@mantine/core";
import { useState } from "react";

// Moves are a tree item's Move up and Move down, when it has a sibling that
// way, and Move to…, which puts it last in one of folders, or at the top
// level (at []).
export type Moves = {
  up?: () => void;
  down?: () => void;
  to: (at: number[]) => void;
  folders: { title: string; at: number[]; depth: number }[];
};

// PageMenu is a page's menu in the tree in edit mode (books-view.md,
// "Editing"): Add page, a new page last in the book's nav, and Remove page.
// Each saves the edit with its op, and the edit goes on. Add page asks only
// for the page's title. moves moves the page in the nav. While busy (an edit
// saves) Add page and Remove page are off.
export function PageMenu({ page, title, onAdd, onRemove, moves, busy }: {
  page: string; // the page's id
  title: string;
  onAdd: (title: string) => Promise<unknown>;
  onRemove: (page: string) => Promise<unknown>;
  moves?: Moves;
  busy?: boolean;
}) {
  const [open, setOpen] = useState<"add" | "remove" | "move">();
  return (
    <>
      <Menu position="bottom-start" withinPortal>
        <Menu.Target>
          <ActionIcon size="xs" variant="subtle" color="gray" className="book-tree-menu" aria-label={`Page menu: ${title}`}>⋯</ActionIcon>
        </Menu.Target>
        <Menu.Dropdown>
          <Menu.Item disabled={busy} onClick={() => setOpen("add")}>Add page</Menu.Item>
          {moves && <MoveItems moves={moves} onMoveTo={() => setOpen("move")} />}
          <Menu.Item color="red" disabled={busy} onClick={() => setOpen("remove")}>Remove page</Menu.Item>
        </Menu.Dropdown>
      </Menu>
      {open === "add" && <TitleForm action="Add page" onClose={() => setOpen(undefined)} onTitle={onAdd} />}
      {open === "move" && moves && <MoveTo moves={moves} onClose={() => setOpen(undefined)} />}
      {open === "remove" && (
        <Modal opened onClose={() => setOpen(undefined)} title="Remove page">
          <Text size="sm">This request will remove {title || page}. Your changes so far are saved with it.</Text>
          <Group justify="flex-end" gap={6} mt="md">
            <Button variant="default" onClick={() => setOpen(undefined)}>Cancel</Button>
            <Button color="red" onClick={() => { setOpen(undefined); void onRemove(page); }}>Remove page</Button>
          </Group>
        </Modal>
      )}
    </>
  );
}

// FolderMenu is a folder's menu in the tree in edit mode, or the book's: New
// folder, a folder in it, and Add page, a page in it. Each asks only for a
// title. label names the menu, and icon is its button's. moves moves a
// folder in the nav, with everything under it. While busy (an edit saves)
// New folder and Add page are off.
export function FolderMenu({ label, icon = "⋯", onFolder, onAdd, moves, busy }: {
  label: string;
  icon?: string;
  onFolder: (title: string) => Promise<unknown>;
  onAdd: (title: string) => Promise<unknown>;
  moves?: Moves;
  busy?: boolean;
}) {
  const [open, setOpen] = useState<"folder" | "add" | "move">();
  return (
    <>
      <Menu position="bottom-start" withinPortal>
        <Menu.Target>
          <ActionIcon size="xs" variant="subtle" color="gray" className="book-tree-menu" aria-label={label}>{icon}</ActionIcon>
        </Menu.Target>
        <Menu.Dropdown>
          <Menu.Item disabled={busy} onClick={() => setOpen("folder")}>New folder</Menu.Item>
          <Menu.Item disabled={busy} onClick={() => setOpen("add")}>Add page</Menu.Item>
          {moves && <MoveItems moves={moves} onMoveTo={() => setOpen("move")} />}
        </Menu.Dropdown>
      </Menu>
      {open === "folder" && <TitleForm action="New folder" onClose={() => setOpen(undefined)} onTitle={onFolder} />}
      {open === "add" && <TitleForm action="Add page" onClose={() => setOpen(undefined)} onTitle={onAdd} />}
      {open === "move" && moves && <MoveTo moves={moves} onClose={() => setOpen(undefined)} />}
    </>
  );
}

// TitleForm asks for a title, the only field of New folder and Add page:
// the tree picks the path from it.
function TitleForm({ action, onClose, onTitle }: { action: string; onClose: () => void; onTitle: (title: string) => Promise<unknown> }) {
  const [title, setTitle] = useState("");
  const ok = title.trim() !== "";
  return (
    <Modal opened onClose={onClose} title={action}>
      <Stack gap="sm">
        <TextInput label="Title" value={title} onChange={(e) => setTitle(e.currentTarget.value)} data-autofocus />
        <Group justify="flex-end" gap={6}>
          <Button variant="default" onClick={onClose}>Cancel</Button>
          <Button disabled={!ok} onClick={() => { onClose(); void onTitle(title.trim()); }}>{action}</Button>
        </Group>
      </Stack>
    </Modal>
  );
}

// MoveItems are a menu's Move up, Move down and Move to…; up and down are
// off where the item has no sibling that way.
function MoveItems({ moves, onMoveTo }: { moves: Moves; onMoveTo: () => void }) {
  return (
    <>
      <Menu.Divider />
      <Menu.Item disabled={!moves.up} onClick={moves.up}>Move up</Menu.Item>
      <Menu.Item disabled={!moves.down} onClick={moves.down}>Move down</Menu.Item>
      <Menu.Item onClick={onMoveTo}>Move to…</Menu.Item>
      <Menu.Divider />
    </>
  );
}

// MoveTo picks the folder Move to… puts the item in, last: the top level or
// one of the folders, indented by depth.
function MoveTo({ moves, onClose }: { moves: Moves; onClose: () => void }) {
  const pick = (at: number[]) => {
    onClose();
    moves.to(at);
  };
  return (
    <Modal opened onClose={onClose} title="Move to">
      <Stack gap={2}>
        <Button variant="subtle" justify="flex-start" onClick={() => pick([])} data-autofocus>Top level</Button>
        {moves.folders.map((f) => (
          <Button key={f.at.join(".")} variant="subtle" justify="flex-start" pl={12 + 16 * (f.depth + 1)} onClick={() => pick(f.at)}>{f.title}</Button>
        ))}
      </Stack>
      <Group justify="flex-end" mt="md">
        <Button variant="default" onClick={onClose}>Cancel</Button>
      </Group>
    </Modal>
  );
}
