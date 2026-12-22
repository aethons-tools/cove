import { ActionIcon, Button, Group, Menu, Modal, Stack, Text, TextInput } from "@mantine/core";
import { useState } from "react";
import { dirname, join } from "../render/path";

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
      {open === "add" && <AddPage near={path} onClose={() => setOpen(undefined)} onAdd={onAdd} />}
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

// slug is a title as a file name.
const slug = (t: string) => t.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-|-$/g, "");

function AddPage({ near, onClose, onAdd }: { near: string; onClose: () => void; onAdd: (path: string, title: string) => Promise<unknown> }) {
  const [title, setTitle] = useState("");
  const [path, setPath] = useState<string>();
  const shown = path ?? (title ? join(dirname(near), `${slug(title)}.md`) : "");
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
