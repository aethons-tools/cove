import { Alert, Badge, Button, Checkbox, Group, Input, NativeSelect, Stack, Text, Title } from "@mantine/core";
import { useRef, useState, type ReactNode } from "react";
import { ApiError } from "../../api/client";
import type { ProjectBooksSave, ProjectDetail } from "../api/types";
import { useConfigEditable } from "../branch/branch";
import { Cancelled } from "../ui/cancelled";
import { Section } from "../ui/Section";
import { ProjectGate } from "./ProjectPage";
import { useProjectWrite } from "./useProject";

// BooksPage is a project's Books: who may write, review and approve its
// books (project.yml's books).
export function BooksPage() {
  return <ProjectGate body={(d) => <Books key={d.name} d={d} />} />;
}

function Books({ d }: { d: ProjectDetail }) {
  return (
    <Stack>
      <div>
        <Title order={2}>Books</Title>
        <Text size="sm" c="dimmed">who may change {d.name}'s books</Text>
      </div>
      {/* Keyed by the stored settings: a save's answer resets the draft to them. */}
      <Settings key={JSON.stringify([d.writers, d.reviewer, d.approvers])} d={d} />
    </Stack>
  );
}

type Draft = { writers: string[]; reviewer: string; approvers: string[] };
// Problems are keyed by field: writers, reviewer or approvers.
type Problems = Record<string, string>;

function draftOf(d: ProjectDetail): Draft {
  return { writers: d.writers, reviewer: d.reviewer, approvers: d.approvers };
}

function saveOf(dr: Draft): ProjectBooksSave {
  return { writers: dr.writers, reviewer: dr.reviewer, approvers: dr.approvers };
}

// serverProblems puts the server's field errors on the draft's fields.
function serverProblems(e: ApiError): Problems {
  const ps: Problems = {};
  for (const f of e.fields) ps[f.field] ??= f.message.charAt(0).toUpperCase() + f.message.slice(1);
  return ps;
}

const SHOWN = /^(writers|reviewer|approvers)$/;

// Settings is the Books card: one layout for viewing and editing — each
// field shows its value until Edit turns it into its input, and Save sends
// every field in one request. The server's problems show at their fields.
function Settings({ d }: { d: ProjectDetail }) {
  const write = useProjectWrite(d.name);
  const editable = useConfigEditable();
  const [draft, setDraft] = useState<Draft>(() => draftOf(d));
  const [before, setBefore] = useState<Draft | null>(null);
  const [server, setServer] = useState<Problems>({});
  const [failure, setFailure] = useState("");
  const [busy, setBusy] = useState(false);
  const running = useRef(false);
  const editing = before !== null && editable;
  // The config branch closed mid-edit: drop the unsaved draft.
  if (before !== null && !editable) { setDraft(before); setBefore(null); setServer({}); setFailure(""); }

  const problems: Problems = editing ? { ...server } : {};
  const count = Object.keys(problems).length;
  const elsewhere = Object.entries(problems).filter(([k]) => !SHOWN.test(k));
  // change sets the draft and drops the server's problems at the fields it touched.
  const change = (patch: Partial<Draft>, ...fields: string[]) => {
    setDraft({ ...draft, ...patch });
    setServer((s) => Object.fromEntries(Object.entries(s).filter(([k]) => !fields.some((f) => k === f || k.startsWith(f + "[")))));
  };

  const edit = () => { setBefore(draft); setServer({}); setFailure(""); };
  const cancel = () => { if (before) setDraft(before); setBefore(null); setServer({}); setFailure(""); };
  const save = async () => {
    if (running.current) return;
    running.current = true;
    setBusy(true);
    try {
      await write.mutateAsync({ path: "books", body: saveOf(draft), put: true });
      setBefore(null);
      setServer({});
      setFailure("");
    } catch (e: unknown) {
      if (e instanceof Cancelled) return;
      if (e instanceof ApiError && e.fields.length > 0) { setServer(serverProblems(e)); setFailure(""); }
      else setFailure(e instanceof Error ? e.message : String(e));
    } finally {
      running.current = false;
      setBusy(false);
    }
  };

  // A stored name the project no longer has stays listed, so saving can drop it.
  const withStored = (options: string[], stored: string[]) => [...options, ...stored.filter((x) => !options.includes(x))];
  const roles = (stored: string[]) => withStored(d.roleNames, stored);
  const members = withStored(d.members.map((m) => m.name).sort(), d.approvers);
  const list = (xs: string[]) => <Text size="sm">{xs.length ? xs.join(", ") : "None."}</Text>;
  // picks lists options to check. Checkbox.Group appends a checked option,
  // so onChange gets the picks in stored's order, then options' order:
  // unchecking and checking one again leaves project.yml as it was.
  const picks = (label: string, options: string[], stored: string[], value: string[], onChange: (v: string[]) => void, none: string) => options.length === 0
    ? <Text size="sm" c="dimmed">{none}</Text>
    : (
      <div role="group" aria-label={label}>
        <Checkbox.Group value={value} onChange={(v) => onChange([...stored, ...options].filter((o, i, all) => v.includes(o) && all.indexOf(o) === i))}>
          <Group gap="md" mt={4}>{options.map((o) => <Checkbox key={o} value={o} label={o} />)}</Group>
        </Checkbox.Group>
      </div>
    );

  const footer = (editable || editing) && (
    <Group justify="space-between" wrap="wrap" gap="xs">
      <Text size="sm" c={count ? "red" : "dimmed"}>{editing && (count ? `${count} problem${count > 1 ? "s" : ""} to fix before saving` : "Ready to save")}</Text>
      <Group gap="xs">
        {editing ? <>
          <Button variant="default" onClick={cancel} disabled={busy}>Cancel</Button>
          <Button onClick={() => void save()} loading={busy} disabled={count > 0}>Save</Button>
        </> : <Button data-action="edit" onClick={edit}>Edit</Button>}
      </Group>
    </Group>
  );

  return (
    <Section title="Books settings" sub="project.yml's books" actions={editing && <Badge variant="light" tt="none">Editing</Badge>} footer={footer || undefined}>
      <Stack gap="lg">
        <Field label="Agents that write books" error={problems.writers}
          help="The roles whose agents may write requests and change the project's map. Every member of the project can write requests in the Books tab.">
          {editing ? picks("Agents that write books", roles(draft.writers), d.writers, draft.writers, (v) => change({ writers: v }, "writers"), "The project has no roles.") : list(draft.writers)}
        </Field>
        <Field label="Reviewer" error={problems.reviewer} help="The role whose agent Jam asks for a review when a request is proposed.">
          {editing
            ? <NativeSelect aria-label="Reviewer" maw={260} value={draft.reviewer} error={!!problems.reviewer} onChange={(e) => change({ reviewer: e.currentTarget.value }, "reviewer")}
                data={[{ value: "", label: "None" }, ...roles(draft.reviewer ? [draft.reviewer] : [])]} />
            : <Text size="sm">{draft.reviewer || "None."}</Text>}
        </Field>
        <Field label="Approvers" error={problems.approvers} help="The people who may approve, apply, and remove requests.">
          {editing ? picks("Approvers", members, d.approvers, draft.approvers, (v) => change({ approvers: v }, "approvers"), "The project has no members.") : list(draft.approvers)}
        </Field>
        {elsewhere.length > 0 && <Alert color="red" p="xs">{elsewhere.map(([k, v]) => <Text key={k} size="sm">{v}</Text>)}</Alert>}
        {failure && <Alert color="red" p="xs">{failure}</Alert>}
      </Stack>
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
