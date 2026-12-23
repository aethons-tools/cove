import { Autocomplete, Button, Group, Modal, Stack, TextInput } from "@mantine/core";
import { useState } from "react";
import type { BookRequest } from "../../api/types";
import { useStatus } from "../../status/StatusPage";
import { createRequest } from "../api";

// NewRequest is New spec, in the version switch (books-view.md, "Editing";
// specs.md): the work item the spec is for, picked by its key or title from
// the project's tickets, and the title and changelog; Create makes the
// item's draft spec, and onCreated shows it.
export function NewRequest({ project, onCreated }: { project: string; onCreated: (r: BookRequest) => void }) {
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button size="xs" variant="default" onClick={() => setOpen(true)}>New spec</Button>
      {open && <NewRequestForm project={project} onClose={() => setOpen(false)} onCreated={onCreated} />}
    </>
  );
}

function NewRequestForm({ project, onClose, onCreated }: { project: string; onClose: () => void; onCreated: (r: BookRequest) => void }) {
  const status = useStatus(project);
  const [ticket, setTicket] = useState("");
  const [title, setTitle] = useState("");
  const [changelog, setChangelog] = useState("");
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<{ field: "ticket" | "form"; message: string }>();
  const tickets = (status.data?.tickets ?? []).map((t) => ({ value: `${t.identifier} · ${t.title}`, key: t.identifier, title: t.title }));
  // A ticket picked from the list fills an empty title.
  const pick = (v: string) => {
    setTicket(v);
    const t = tickets.find((x) => x.value === v);
    if (t && !title) setTitle(t.title);
  };
  const create = async () => {
    const unit = (tickets.find((t) => t.value === ticket)?.key ?? ticket).trim();
    setBusy(true);
    setFailed(undefined);
    try {
      const r = await createRequest(project, unit, title, changelog);
      onClose();
      onCreated(r);
    } catch (e) {
      const status = (e as { status?: number }).status;
      setFailed({ field: status === 404 || status === 409 ? "ticket" : "form", message: e instanceof Error ? e.message : String(e) });
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal opened onClose={onClose} title="New spec">
      <Stack gap="sm">
        <Autocomplete label="Work item" description="The work item the spec is for: its key, or pick it by its title" data={tickets.map((t) => t.value)}
          value={ticket} onChange={pick} error={failed?.field === "ticket" ? failed.message : undefined} data-autofocus />
        <TextInput label="Title" value={title} onChange={(e) => setTitle(e.currentTarget.value)} />
        <TextInput label="Changelog" description="The one line the books' changes list shows" value={changelog}
          onChange={(e) => setChangelog(e.currentTarget.value)} error={failed?.field === "form" ? failed.message : undefined} />
        <Group justify="flex-end" gap={6}>
          <Button variant="default" onClick={onClose}>Cancel</Button>
          <Button loading={busy} disabled={!ticket.trim() || !title.trim() || !changelog.trim()} onClick={() => void create()}>Create</Button>
        </Group>
      </Stack>
    </Modal>
  );
}
