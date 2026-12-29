import { Alert, Button, Group, Modal, Select, Stack } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { useNavigate } from "react-router";
import { apiPost, type ApiError } from "../api/client";
import type { WorkUnit } from "../api/types";
import { workPath } from "../paths";
import { createFields, ItemFields, itemValues } from "./ItemFields";

// NewItem is the New item form (work-units.md#the-page), in a dialog: a
// new unit in one of projects (those in scope), its title and optionally
// its other fields, as Edit has them. Create sends item_create and opens the
// new unit: onCreated, as the Work tab's tree does, else its page; a
// refusal, such as a project with no key-prefix, says why in the form. The
// form mounts on each opening, so it opens empty.
export function NewItem({ projects, opened, onClose, onCreated }: {
  projects: string[]; opened: boolean; onClose: () => void; onCreated?: (u: WorkUnit) => void;
}) {
  return (
    <Modal opened={opened} onClose={onClose} title="New item" size="lg">
      <NewItemForm projects={projects} onClose={onClose} onCreated={onCreated} />
    </Modal>
  );
}

function NewItemForm({ projects, onClose, onCreated }: { projects: string[]; onClose: () => void; onCreated?: (u: WorkUnit) => void }) {
  const [project, setProject] = useState(projects[0] ?? "");
  const [v, setV] = useState(() => itemValues());
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState("");
  const go = useNavigate();
  const client = useQueryClient();
  const create = async () => {
    setBusy(true);
    try {
      const u = await apiPost<WorkUnit>(`projects/${encodeURIComponent(project)}/work`, createFields(v));
      void client.invalidateQueries({ queryKey: ["work-items", project] });
      onClose();
      if (onCreated) onCreated(u);
      else void go(workPath(u.key));
    } catch (e) {
      setProblem((e as ApiError).message);
    } finally {
      setBusy(false);
    }
  };
  return (
    <form onSubmit={(e) => { e.preventDefault(); void create(); }}>
      <Stack>
        {projects.length > 1 && (
          <Select label="Project" allowDeselect={false} value={project} data={projects}
            onChange={(p) => { setProject(p ?? ""); setV({ ...v, parent: "", blockers: [], pages: [] }); }} />
        )}
        <ItemFields project={project} value={v} onChange={setV} />
        {problem && <Alert color="red">{problem}</Alert>}
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>Cancel</Button>
          <Button type="submit" loading={busy} disabled={!v.title.trim() || !project}>Create</Button>
        </Group>
      </Stack>
    </form>
  );
}
