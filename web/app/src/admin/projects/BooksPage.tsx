import { ActionIcon, Alert, Badge, Button, Checkbox, Group, Input, NativeSelect, Stack, Table, Text, TextInput, Title } from "@mantine/core";
import { useRef, useState, type ReactNode } from "react";
import { ApiError } from "../../api/client";
import type { ProjectBooksSave, ProjectDetail } from "../api/types";
import { useConfigEditable } from "../branch/branch";
import { Cancelled } from "../ui/cancelled";
import { Section } from "../ui/Section";
import { ProjectGate } from "./ProjectPage";
import { useProjectWrite } from "./useProject";

// BooksPage is a project's Books: who may import, write, review and approve
// its books, and where Jam writes each book's copy (project.yml's books).
export function BooksPage() {
  return <ProjectGate body={(d) => <Books key={d.name} d={d} />} />;
}

function Books({ d }: { d: ProjectDetail }) {
  return (
    <Stack>
      <div>
        <Title order={2}>Books</Title>
        <Text size="sm" c="dimmed">who may change {d.name}'s books, and where Jam keeps a copy of them</Text>
      </div>
      {/* Keyed by the stored settings: a save's answer resets the draft to them. */}
      <Settings key={JSON.stringify([d.importers, d.writers, d.reviewer, d.approvers, d.copies])} d={d} />
    </Stack>
  );
}

// CopyRow is one book's copy in the draft; key keeps a row's inputs across
// edits to its book.
type CopyRow = { key: number; book: string; repo: string; path: string };
type Draft = { importers: string[]; writers: string[]; reviewer: string; approvers: string[]; copies: CopyRow[] };
// Problems are keyed by field: importers, writers, reviewer, approvers, or a
// copy row's copies[i].book, copies[i].repo, copies[i].path.
type Problems = Record<string, string>;

let nextKey = 0;

function draftOf(d: ProjectDetail): Draft {
  const copies = Object.entries(d.copies).sort(([a], [b]) => a.localeCompare(b)).map(([book, c]) => ({ key: nextKey++, book, repo: c.repo, path: c.path }));
  return { importers: d.importers, writers: d.writers, reviewer: d.reviewer, approvers: d.approvers, copies };
}

function saveOf(dr: Draft): ProjectBooksSave {
  const copies: ProjectBooksSave["copies"] = {};
  for (const c of dr.copies) copies[c.book.trim()] = { repo: c.repo, path: c.path.trim() };
  return { importers: dr.importers, writers: dr.writers, reviewer: dr.reviewer, approvers: dr.approvers, copies };
}

// problemsOf is the draft's own problems, which block saving: each copy
// names its book once, and picks a repository and a folder.
function problemsOf(dr: Draft): Problems {
  const ps: Problems = {};
  dr.copies.forEach((c, i) => {
    const book = c.book.trim();
    if (!book) ps[`copies[${i}].book`] = "Name the book's folder";
    else if (dr.copies.some((o, j) => j < i && o.book.trim() === book)) ps[`copies[${i}].book`] = `${book} has a copy already`;
    if (!c.repo) ps[`copies[${i}].repo`] = "Pick a repository";
    if (!c.path.trim()) ps[`copies[${i}].path`] = "Name the folder";
  });
  return ps;
}

// serverProblems puts the server's field errors on the draft's fields: a
// copy's (copies.<book>, copies.<book>.repo, .path) on that book's row.
function serverProblems(dr: Draft, e: ApiError): Problems {
  const ps: Problems = {};
  for (const f of e.fields) {
    const m = /^copies\.(.+?)(?:\.(repo|path))?$/.exec(f.field);
    const i = m ? dr.copies.findIndex((c) => c.book.trim() === m[1]) : -1;
    const key = m && i >= 0 ? `copies[${i}].${m[2] ?? "book"}` : f.field;
    ps[key] ??= f.message.charAt(0).toUpperCase() + f.message.slice(1);
  }
  return ps;
}

const SHOWN = /^(importers|writers|reviewer|approvers|copies\[\d+\]\.(book|repo|path))$/;

// Settings is the Books card: one layout for viewing and editing — each
// field shows its value until Edit turns it into its input, and Save sends
// every field in one request. Problems show at their fields, the draft's
// own and the server's alike.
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

  const problems: Problems = editing ? { ...server, ...problemsOf(draft) } : {};
  const count = Object.keys(problems).length;
  const elsewhere = Object.entries(problems).filter(([k]) => !SHOWN.test(k));
  // change sets the draft and drops the server's problems at the fields it touched.
  const change = (patch: Partial<Draft>, ...fields: string[]) => {
    setDraft({ ...draft, ...patch });
    setServer((s) => Object.fromEntries(Object.entries(s).filter(([k]) => !fields.some((f) => k === f || k.startsWith(f + "[")))));
  };
  const setCopy = (i: number, patch: Partial<CopyRow>, field: string) =>
    change({ copies: draft.copies.map((c, j) => (j === i ? { ...c, ...patch } : c)) }, `copies[${i}].${field}`);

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
      if (e instanceof ApiError && e.fields.length > 0) { setServer(serverProblems(draft, e)); setFailure(""); }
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
        <Field label="Agents that import books" error={problems.importers}
          help="The roles whose agents may copy the project's books into Jam from its repository, before the project writes its books in Jam.">
          {editing ? picks("Agents that import books", roles(draft.importers), d.importers, draft.importers, (v) => change({ importers: v }, "importers"), "The project has no roles.") : list(draft.importers)}
        </Field>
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
        <Field label="Copies" help="For each book, the repository and the folder where Jam writes its copy. Once a book has a copy, the project writes its books only in Jam.">
          <Copies draft={draft} editing={editing} repos={withStored(d.repoNames, draft.copies.map((c) => c.repo).filter(Boolean))} problems={problems}
            onChange={setCopy} onAdd={() => change({ copies: [...draft.copies, { key: nextKey++, book: "", repo: d.repoNames[0] ?? "", path: "" }] }, "copies")}
            onRemove={(i) => change({ copies: draft.copies.filter((_, j) => j !== i) }, "copies")} />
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

// Copies is the copies table, a row per book: its folder, repository and
// folder in that repository; inputs while editing.
function Copies({ draft, editing, repos, problems, onChange, onAdd, onRemove }: {
  draft: Draft; editing: boolean; repos: string[]; problems: Problems;
  onChange: (i: number, patch: Partial<CopyRow>, field: string) => void; onAdd: () => void; onRemove: (i: number) => void;
}) {
  if (!editing && draft.copies.length === 0) return <Text size="sm">None.</Text>;
  return (
    <Stack gap={6} mt={4}>
      <Table withRowBorders={false} verticalSpacing={4} horizontalSpacing="xs">
        <Table.Thead>
          <Table.Tr><Table.Th>Book</Table.Th><Table.Th>Repository</Table.Th><Table.Th>Folder</Table.Th>{editing && <Table.Th />}</Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {draft.copies.map((c, i) => {
            const p = (k: string) => problems[`copies[${i}].${k}`];
            const name = c.book.trim() || `copy ${i + 1}`;
            return editing ? (
              <Table.Tr key={c.key}>
                <Table.Td><TextInput aria-label={`Book, ${name}`} size="sm" value={c.book} placeholder="help" error={p("book")} onChange={(e) => onChange(i, { book: e.currentTarget.value }, "book")} /></Table.Td>
                <Table.Td>
                  {repos.length === 0 ? <Text size="sm" c="red">The project has no repositories.</Text>
                    : <NativeSelect aria-label={`Repository, ${name}`} size="sm" value={c.repo} error={p("repo")} onChange={(e) => onChange(i, { repo: e.currentTarget.value }, "repo")}
                        data={[...(c.repo ? [] : [{ value: "", label: "Pick a repository" }]), ...repos]} />}
                </Table.Td>
                <Table.Td><TextInput aria-label={`Folder, ${name}`} size="sm" value={c.path} placeholder="metafore/books/help" error={p("path")} onChange={(e) => onChange(i, { path: e.currentTarget.value }, "path")}
                  styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }} /></Table.Td>
                <Table.Td><ActionIcon variant="subtle" color="gray" aria-label={`Remove ${name}`} onClick={() => onRemove(i)}>✕</ActionIcon></Table.Td>
              </Table.Tr>
            ) : (
              <Table.Tr key={c.key}>
                <Table.Td><Text size="sm">{c.book}</Text></Table.Td>
                <Table.Td><Text size="sm">{c.repo}</Text></Table.Td>
                <Table.Td><Text size="sm" ff="monospace">{c.path}</Text></Table.Td>
              </Table.Tr>
            );
          })}
        </Table.Tbody>
      </Table>
      {editing && <Group><Button variant="subtle" size="compact-sm" onClick={onAdd}>+ Add a copy</Button></Group>}
    </Stack>
  );
}
