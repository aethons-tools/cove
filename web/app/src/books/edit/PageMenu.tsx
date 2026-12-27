import { ActionIcon, Button, Group, Menu, Modal, Stack, Text, TextInput } from "@mantine/core";
import { useState } from "react";
import { dirname, join, slug } from "../render/path";

// PageMenu is a page's menu in the tree in edit mode (books-view.md,
// "Editing"): Add page, a new page beside it, and Remove page. Each saves
// the edit with its op, and the edit goes on.
export function PageMenu({ path, title, onAdd, onRemove }: {
  path: string; // in the book, with .md
  title: string;
  onAdd: (path: string, title: string) => Promise<unknown>;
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
      {open === "add" && <AddPage dir={dirname(path)} onClose={() => setOpen(undefined)} onAdd={onAdd} />}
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
// the book's: New folder, a folder in it, and Add page, a page in it. label
// names the menu, and icon is its button's.
export function FolderMenu({ label, icon = "⋯", folder, onFolder, onAdd }: {
  label: string;
  icon?: string;
  folder: string; // in the book, "" for its top
  onFolder: (title: string, folder: string) => Promise<unknown>;
  onAdd: (path: string, title: string) => Promise<unknown>;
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
      {open === "folder" && <NewFolder dir={folder || "."} onClose={() => setOpen(undefined)} onFolder={onFolder} />}
      {open === "add" && <AddPage dir={folder || "."} onClose={() => setOpen(undefined)} onAdd={onAdd} />}
    </>
  );
}

function NewFolder({ dir, onClose, onFolder }: { dir: string; onClose: () => void; onFolder: (title: string, folder: string) => Promise<unknown> }) {
  const [title, setTitle] = useState("");
  const [name, setName] = useState<string>();
  const shown = name ?? slug(title);
  const ok = title.trim() !== "" && /^[\w.-]+$/.test(shown) && shown !== "." && shown !== "..";
  return (
    <Modal opened onClose={onClose} title="New folder">
      <Stack gap="sm">
        <TextInput label="Title" value={title} onChange={(e) => setTitle(e.currentTarget.value)} data-autofocus />
        <TextInput label="Folder name" description={`Its pages go in ${join(dir, shown || "…")}/`} value={shown} onChange={(e) => setName(e.currentTarget.value)} />
        <Group justify="flex-end" gap={6}>
          <Button variant="default" onClick={onClose}>Cancel</Button>
          <Button disabled={!ok} onClick={() => { onClose(); void onFolder(title.trim(), join(dir, shown)); }}>New folder</Button>
        </Group>
      </Stack>
    </Modal>
  );
}

function AddPage({ dir, onClose, onAdd }: { dir: string; onClose: () => void; onAdd: (path: string, title: string) => Promise<unknown> }) {
  const [title, setTitle] = useState("");
  const [path, setPath] = useState<string>();
  const shown = path ?? (title ? join(dir, `${slug(title)}.md`) : "");
  const ok = title.trim() !== "" && /^[\w.-]+(\/[\w.-]+)*\.md$/.test(shown) && !shown.split("/").some((s) => s === "." || s === "..");
  return (
    <Modal opened onClose={onClose} title="Add page">
      <Stack gap="sm">
        <TextInput label="Title" value={title} onChange={(e) => setTitle(e.currentTarget.value)} data-autofocus />
        <TextInput label="Path" description="Where the page goes in the book" value={shown} onChange={(e) => setPath(e.currentTarget.value)} />
        <Group justify="flex-end" gap={6}>
          <Button variant="default" onClick={onClose}>Cancel</Button>
          <Button disabled={!ok} onClick={() => { onClose(); void onAdd(shown, title.trim()); }}>Add page</Button>
        </Group>
      </Stack>
    </Modal>
  );
}
