import { Alert, Anchor, Badge, Button, Group, Stack, Text, Title } from "@mantine/core";
import { useState } from "react";
import type { BookRequest, BookRequestEntry } from "../../api/types";
import { workPath } from "../../paths";
import { moveRequest } from "../api";
import { stateOf } from "../PagePanel";
import { parseRequest } from "../render/model";
import type { Edit } from "./useEdit";
import { BooksLink } from "../where";

type Move = "propose" | "approve" | "apply" | "remove";
const MOVES: { move: Move; label: string }[] = [
  { move: "propose", label: "Propose" }, { move: "approve", label: "Approve" }, { move: "apply", label: "Apply" }, { move: "remove", label: "Remove" },
];

// RequestPanel is the page panel's place while a work item's spec is shown
// (books-view.md, "Editing"; specs.md): its title, changelog, spec state,
// Check state and findings, the specs it's written after, the pages it
// changes, a link to its work item's page (whose log is its conversation),
// and the buttons its state and the viewer's rights allow
// (BookRequest.moves). In edit mode it has Save and Cancel instead, and says
// why Save is off.
export function RequestPanel({ project, request, entry, edit, pageHref, onMoved }: {
  project: string;
  request: BookRequest;
  entry?: BookRequestEntry;
  edit: Edit;
  pageHref: (page: string) => string | undefined; // a page's route, by its path under metafore/books/
  onMoved: (r: BookRequest) => void;
}) {
  const [busy, setBusy] = useState<Move>();
  const [failed, setFailed] = useState<string>();
  const parsed = parseRequest(request.id, request.config);
  const changelog = parsed?.changelog ?? "";
  const editing = edit.session?.id === request.id;
  const check = stateOf(request.state);
  const errors = (request.state?.errors ?? 0) > 0 || request.findings.some((f) => f.level === "error");
  const pages = [
    ...(entry?.pages ?? []).map((p) => ({ p, note: "" })),
    ...request.files.filter((f) => f.path.endsWith(".md")).map((f) => ({ p: f.path, note: "new" })),
    ...[...(parsed?.removes ?? [])].map((p) => ({ p, note: "removed" })),
  ];
  const move = async (m: Move) => {
    setBusy(m);
    setFailed(undefined);
    try {
      onMoved(await moveRequest(project, request.id, m, request.version));
    } catch (e) {
      setFailed(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(undefined);
    }
  };
  return (
    <Stack gap="sm" className="book-panel" component="aside" aria-label="Spec">
      <section>
        <Title order={5}>{request.title || request.id}</Title>
        <Text size="xs" c="dimmed">
          {request.id} · <Anchor component={BooksLink} to={workPath(request.id)} size="xs">Work item</Anchor> · version {request.version}
        </Text>
      </section>
      <section>
        <Title order={6}>Spec state</Title>
        <Badge size="sm" variant="light" aria-label="Spec state">{request.lifecycle}</Badge>
      </section>
      <section>
        <Title order={6}>Check</Title>
        <Badge size="sm" variant="light" color={check.color}>{check.text}</Badge>
        {request.findings.length > 0 && (
          <ul aria-label="Findings">
            {request.findings.map((f, i) => (
              <li key={i}><Text span size="xs" c={f.level === "error" ? "red" : "dimmed"}>{f.level}</Text>{" "}
                <Text span size="sm">{f.message}</Text>{f.file && <Text span size="xs" c="dimmed" ff="monospace"> {f.file}{f.line ? `:${f.line}` : ""}</Text>}</li>
            ))}
          </ul>
        )}
      </section>
      {changelog && (
        <section>
          <Title order={6}>Changelog</Title>
          <Text size="sm">{changelog}</Text>
        </section>
      )}
      <section>
        <Title order={6}>Written after</Title>
        {parsed?.after.length ? <Text size="sm">{parsed.after.join(", ")}</Text> : <Text size="sm" c="dimmed">None.</Text>}
      </section>
      <section>
        <Title order={6}>Pages it changes</Title>
        {pages.length === 0
          ? <Text size="sm" c="dimmed">None yet.</Text>
          : (
            <ul aria-label="Pages it changes">
              {pages.map(({ p, note }) => {
                const href = pageHref(p);
                return (
                  <li key={`${p}${note}`}>
                    {href ? <Anchor component={BooksLink} to={href} size="sm">{p}</Anchor> : <Text span size="sm">{p}</Text>}
                    {note && <Text span size="xs" c="dimmed"> ({note})</Text>}
                  </li>
                );
              })}
            </ul>
          )}
      </section>
      {editing
        ? (
          <section>
            {edit.conflict && (
              <Alert color="orange" p="xs" mb="xs" role="alert" title="Someone else saved this spec">
                <Text size="sm">{edit.conflict}</Text>
                <Button size="compact-xs" mt={6} onClick={() => void edit.reload()}>Reload</Button>
              </Alert>
            )}
            {edit.refused && !edit.refused.page && <Text size="sm" c="red" role="alert" mb="xs">{edit.refused.message}</Text>}
            {edit.refused?.page && <Text size="xs" c="red" mb="xs">Jam refused the edit: it shows on the page. Change the page to save again.</Text>}
            <Group gap={6} justify="flex-end">
              <Button size="xs" variant="default" onClick={edit.cancel}>Cancel</Button>
              <Button size="xs" loading={edit.saving} disabled={!edit.dirty || !!edit.refused || !!edit.conflict} onClick={() => void edit.save()}>Save</Button>
            </Group>
          </section>
        )
        : (
          <section>
            <Group gap={6}>
              {request.moves.includes("edit") && <Button size="xs" variant="default" onClick={() => edit.start(request)}>Edit</Button>}
              {MOVES.filter(({ move: m }) => request.moves.includes(m)).map(({ move: m, label }) => (
                <Button key={m} size="xs" variant={m === "approve" ? "filled" : "default"} loading={busy === m}
                  disabled={!!busy || (m === "approve" && errors)} title={m === "approve" && errors ? "Fix the spec's errors first" : undefined}
                  onClick={() => void move(m)}>{label}</Button>
              ))}
            </Group>
            {failed && <Text size="sm" c="red" role="alert" mt={6}>{failed}</Text>}
          </section>
        )}
    </Stack>
  );
}
