import { ActionIcon, Button, Group, Menu, Modal, Stack, Text, TextInput } from "@mantine/core";
import { useState } from "react";

// PageMenu is a page's menu in the tree in edit mode (books-view.md,
// "Editing"): Add page, a new page beside it, and Remove page. Each saves
// the edit with its op, and the edit goes on. Add page asks only for the
// page's title: onAdd picks its path.
export function PageMenu({ path, title, onAdd, onRemove }: {
  path: string; // in the book, with .md
  title: string;
  onAdd: (title: string) => Promise<unknown>;
  onRemove: (path: string) => Promise<unknown>;
}) {
  const [open, setOpen] = useState<"add" | "remove">();
  return (
    <>
      <Menu position="bottom-start" withinPortal>
        <Menu.Target>
          <ActionIcon size="xs" variant="subtle" color="gray" className="book-tree-menu" aria-label={`Page menu: ${title}`}>⋯</ActionIcon>
        </Menu.Target>
        <Menu.Dropdown>
          <Menu.Item onClick={() => setOpen("add")}>Add page</Menu.Item>
          <Menu.Item color="red" onClick={() => setOpen("remove")}>Remove page</Menu.Item>
        </Menu.Dropdown>
      </Menu>
      {open === "add" && <TitleForm action="Add page" onClose={() => setOpen(undefined)} onTitle={onAdd} />}
      {open === "remove" && (
        <Modal opened onClose={() => setOpen(undefined)} title="Remove page">
          <Text size="sm">This request will remove {title || path}. Your changes so far are saved with it.</Text>
          <Group justify="flex-end" gap={6} mt="md">
            <Button variant="default" onClick={() => setOpen(undefined)}>Cancel</Button>
            <Button color="red" onClick={() => { setOpen(undefined); void onRemove(path); }}>Remove page</Button>
          </Group>
        </Modal>
      )}
    </>
  );
}

// FolderMenu is a folder's menu in the tree in edit mode, or with folder ""
// the book's: New folder, a folder in it, and Add page, a page in it. Each
// asks only for a title: onFolder and onAdd pick the path. label names the
// menu, and icon is its button's.
export function FolderMenu({ label, icon = "⋯", onFolder, onAdd }: {
  label: string;
  icon?: string;
  onFolder: (title: string) => Promise<unknown>;
  onAdd: (title: string) => Promise<unknown>;
}) {
  const [open, setOpen] = useState<"folder" | "add">();
  return (
    <>
      <Menu position="bottom-start" withinPortal>
        <Menu.Target>
          <ActionIcon size="xs" variant="subtle" color="gray" className="book-tree-menu" aria-label={label}>{icon}</ActionIcon>
        </Menu.Target>
        <Menu.Dropdown>
          <Menu.Item onClick={() => setOpen("folder")}>New folder</Menu.Item>
          <Menu.Item onClick={() => setOpen("add")}>Add page</Menu.Item>
        </Menu.Dropdown>
      </Menu>
      {open === "folder" && <TitleForm action="New folder" onClose={() => setOpen(undefined)} onTitle={onFolder} />}
      {open === "add" && <TitleForm action="Add page" onClose={() => setOpen(undefined)} onTitle={onAdd} />}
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
