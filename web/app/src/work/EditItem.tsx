import { Alert, Button, Group, Modal, Stack } from "@mantine/core";
import { useState } from "react";
import { apiGet, apiPatch, type ApiError } from "../api/client";
import type { WorkEdit, WorkUnit } from "../api/types";
import { editFields, ItemFields, itemValues } from "./ItemFields";

// EditItem is a unit's Edit (work-units.md#the-page): its fields in a form,
// which Save sends as one item_edit with the seq it read. A unit someone
// else changed meanwhile answers 409, and Reload reads it again, its fields
// in the form. onSaved has the unit as the edit left it. The form mounts on
// each opening, so it reads the unit then; a refresh of the page meanwhile
// leaves it be.
export function EditItem({ unit, project, opened, onClose, onSaved }: {
  unit: WorkUnit;
  project: string;
  opened: boolean;
  onClose: () => void;
  onSaved: (u: WorkUnit) => void;
}) {
  return (
    <Modal opened={opened} onClose={onClose} title={`Edit ${unit.key}`} size="lg">
      <EditForm unit={unit} project={project} onClose={onClose} onSaved={onSaved} />
    </Modal>
  );
}

function EditForm({ unit, project, onClose, onSaved }: {
  unit: WorkUnit;
  project: string;
  onClose: () => void;
  onSaved: (u: WorkUnit) => void;
}) {
  // read is the unit as the form read it: its fields and its seq.
  const [read, setRead] = useState(unit);
  const [v, setV] = useState(() => itemValues(unit));
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<{ conflict: boolean; message: string } | null>(null);
  const path = `work/${encodeURIComponent(read.key)}`;
  const save = async () => {
    const fields = editFields(read, v);
    if (Object.keys(fields).length === 0) return onClose();
    setBusy(true);
    try {
      const req: WorkEdit = { fields, seq: read.seq };
      onSaved(await apiPatch<WorkUnit>(path, req));
      onClose();
    } catch (e) {
      const err = e as ApiError;
      setProblem({ conflict: err.status === 409, message: err.message });
    } finally {
      setBusy(false);
    }
  };
  const reload = async () => {
    setBusy(true);
    try {
      const u = await apiGet<WorkUnit>(path);
      setRead(u);
      setV(itemValues(u));
      setProblem(null);
      onSaved(u);
    } catch (e) {
      setProblem({ conflict: true, message: (e as ApiError).message });
    } finally {
      setBusy(false);
    }
  };
  return (
    <form onSubmit={(e) => { e.preventDefault(); void save(); }}>
      <Stack>
        <ItemFields project={project} self={read.key} pages={read.pages} value={v} onChange={setV} />
        {problem && (problem.conflict
          ? (
            <Alert color="orange" title="Changed meanwhile">
              Someone changed {read.key} since you opened it. Reload it to edit what it is now: your changes here are dropped.
              <Group mt="xs"><Button size="xs" variant="light" color="orange" onClick={() => void reload()} loading={busy}>Reload</Button></Group>
            </Alert>
          )
          : <Alert color="red">{problem.message}</Alert>)}
        <Group justify="flex-end">
          <Button variant="default" onClick={onClose}>Cancel</Button>
          <Button type="submit" loading={busy} disabled={!v.title.trim() || problem?.conflict}>Save</Button>
        </Group>
      </Stack>
    </form>
  );
}
