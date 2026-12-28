import { Alert, Badge, Button, Group, Input, Stack, Text, TextInput, Title } from "@mantine/core";
import { useRef, useState, type ReactNode } from "react";
import { ApiError } from "../../api/client";
import type { ProjectDetail, ProjectWorkSave, WorkTracker } from "../api/types";
import { useConfigEditable } from "../branch/branch";
import { Cancelled } from "../ui/cancelled";
import { Confirm } from "../ui/Confirm";
import { Section } from "../ui/Section";
import { ProjectGate } from "./ProjectPage";
import { useProjectWrite } from "./useProject";

// WorkPage is a project's Work: how it keys its units (project.yml's work).
export function WorkPage() {
  return <ProjectGate body={(d) => <Work key={d.name} d={d} />} />;
}

function Work({ d }: { d: ProjectDetail }) {
  return (
    <Stack>
      <div>
        <Title order={2}>Work</Title>
        <Text size="sm" c="dimmed">how {d.name} keys its units</Text>
      </div>
      {/* Keyed by the stored prefix: a save's answer resets the draft to it. */}
      <Settings key={d.keyPrefix} d={d} />
      {d.tracker && <Cutover key={d.keyPrefix} d={d} tracker={d.tracker} />}
    </Stack>
  );
}

// Settings is the Work card: the key prefix, which Edit turns into its
// input, and the key the next unit takes. The server's problem shows at the
// prefix.
function Settings({ d }: { d: ProjectDetail }) {
  const write = useProjectWrite(d.name);
  const editable = useConfigEditable();
  const [draft, setDraft] = useState(d.keyPrefix);
  const [editing, setEditing] = useState(false);
  const [problem, setProblem] = useState("");
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState(false);
  const running = useRef(false);
  // The config branch closed mid-edit: drop the unsaved draft.
  if (editing && !editable) { setDraft(d.keyPrefix); setEditing(false); setProblem(""); setFailure(""); }

  const edit = () => { setEditing(true); setProblem(""); setFailure(""); };
  const cancel = () => { setDraft(d.keyPrefix); setEditing(false); setProblem(""); setFailure(""); };
  const save = async () => {
    if (running.current) return;
    running.current = true;
    setBusy(true);
    try {
      const body: ProjectWorkSave = { keyPrefix: draft.trim() };
      await write.mutateAsync({ path: "work", body, put: true });
      setEditing(false);
      setProblem("");
      setFailure("");
    } catch (e: unknown) {
      if (e instanceof Cancelled) return;
      const at = fieldProblem(e);
      if (at) { setProblem(at); setFailure(""); }
      else setFailure(e instanceof Error ? e.message : String(e));
    } finally {
      running.current = false;
      setBusy(false);
    }
  };

  const footer = (editable || editing) && (
    <Group justify="flex-end" gap="xs">
      {editing ? <>
        <Button variant="default" onClick={cancel} disabled={busy}>Cancel</Button>
        <Button onClick={() => void save()} loading={busy} disabled={!!problem}>Save</Button>
      </> : <Button data-action="edit" onClick={edit}>Edit</Button>}
    </Group>
  );

  return (
    <Section title="Unit keys" sub="project.yml's work" actions={editing && <Badge variant="light" tt="none">Editing</Badge>} footer={footer || undefined}>
      <Stack gap="lg">
        <Field label="Key prefix" error={editing ? problem : undefined}
          help="New units are <prefix>-<n>: 1 to 10 capital letters or digits, starting with a letter. A project with units already keeps the keys they have.">
          {editing
            ? <TextInput aria-label="Key prefix" maw={200} value={draft} error={!!problem} maxLength={10}
                onChange={(e) => { setDraft(e.currentTarget.value.toUpperCase()); setProblem(""); }} />
            : <Text size="sm">{d.keyPrefix || "None: the project can't create units."}</Text>}
        </Field>
        <Field label="Next unit" help="The key the project's next unit takes.">
          <Text size="sm">{d.nextKey || "Not known."}</Text>
        </Field>
        {failure && <Alert color="red" p="xs">{failure}</Alert>}
      </Stack>
    </Section>
  );
}

// fieldProblem is a refusal's problem at the key prefix, capitalized; ""
// when the refusal names no field.
function fieldProblem(e: unknown): string {
  const at = e instanceof ApiError ? e.fields.find((f) => f.field === "keyPrefix") : undefined;
  return at ? at.message.charAt(0).toUpperCase() + at.message.slice(1) : "";
}

// Cutover is the tracker the project's requisitioner block still names,
// with its units, and Cut over (work-cutover.md): after a confirm that
// names the tracker, it sets the key prefix and drops the tracker in one
// commit. The server's problem shows at the prefix.
function Cutover({ d, tracker }: { d: ProjectDetail; tracker: WorkTracker }) {
  const write = useProjectWrite(d.name);
  const editable = useConfigEditable();
  const [prefix, setPrefix] = useState(d.keyPrefix);
  const [asking, setAsking] = useState(false);
  const [problem, setProblem] = useState("");
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState(false);
  const running = useRef(false);

  const run = async () => {
    if (running.current) return;
    running.current = true;
    setBusy(true);
    try {
      const body: ProjectWorkSave = { keyPrefix: prefix.trim() };
      await write.mutateAsync({ path: "work/cutover", body });
    } catch (e: unknown) {
      if (e instanceof Cancelled) return;
      const at = fieldProblem(e);
      setProblem(at);
      setFailure(at ? "" : e instanceof Error ? e.message : String(e));
    } finally {
      setAsking(false);
      running.current = false;
      setBusy(false);
    }
  };

  const footer = editable && (
    <Group justify="flex-end" gap="xs">
      <Button color="red" data-action="cutover" onClick={() => { setFailure(""); setAsking(true); }} disabled={busy || !!problem || !prefix.trim()} loading={busy}>Cut over</Button>
    </Group>
  );

  return (
    <Section title="Tracker" sub="the requisitioner block's" footer={footer || undefined}>
      <Stack gap="lg">
        <Field label="Tracker" help="Jam holds a unit for each of its issues, and keeps them in step with it until the project cuts over.">
          <Text size="sm">{tracker.name}</Text>
        </Field>
        <Field label="Units" help="The project's units the tracker's issues back.">
          <Text size="sm">{tracker.units} units, {tracker.open} open</Text>
        </Field>
        {editable && (
          <Field label="Key prefix" error={problem}
            help="Cut over sets the key prefix and removes the tracker from the block in one commit. The cutover runs when the branch's merge is applied, and is final.">
            <TextInput aria-label="Cutover key prefix" maw={200} value={prefix} error={!!problem} maxLength={10}
              onChange={(e) => { setPrefix(e.currentTarget.value.toUpperCase()); setProblem(""); }} />
          </Field>
        )}
        {failure && <Alert color="red" p="xs">{failure}</Alert>}
      </Stack>
      <Confirm opened={asking} action="Cut over" color="red" busy={busy} onCancel={() => setAsking(false)} onConfirm={() => void run()}
        text={`Cut ${d.name} over from ${tracker.name}? New units are ${prefix.trim()}-<n>, and once the branch's merge is applied Jam never reads or writes ${tracker.name} again. A cutover is final.`} />
    </Section>
  );
}

// Field is one setting: its label and help, its value or input, and its problem.
function Field({ label, help, error, children }: { label: string; help: string; error?: string; children: ReactNode }) {
  return (
    <Input.Wrapper label={label} description={help} error={error} labelElement="div" inputWrapperOrder={["label", "description", "input", "error"]}>
      <div>{children}</div>
    </Input.Wrapper>
  );
}
