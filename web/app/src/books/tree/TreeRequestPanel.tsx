import { Alert, Anchor, Badge, Button, Group, Stack, Text, Title } from "@mantine/core";
import { useState } from "react";
import type { BookFinding, TreeBookRequest } from "../../api/types";
import { workPath } from "../../paths";
import { ChangeList } from "../ChangeList";
import { stateOf } from "../PagePanel";
import { RequestRefused } from "../api";
import { BooksLink } from "../where";
import { editTreeRequest, moveTreeRequest } from "./api";
import type { TreeEditing } from "./useTreeEdit";

type Move = "propose" | "approve" | "apply" | "remove";
const MOVES: { move: Move; label: string }[] = [
  { move: "propose", label: "Propose" }, { move: "approve", label: "Approve" }, { move: "apply", label: "Apply" }, { move: "remove", label: "Remove" },
];

// TreeRequestPanel is the page panel's place while a spec is shown on a tree
// project: what RequestPanel shows, with the change list in place of the
// pages it changes, and the stale edits it can drop or keep. pageHref is the
// route of a node on a page, by the page's id, in the request.
export function TreeRequestPanel({ project, request, edit, pageHref, onMoved }: {
  project: string;
  request: TreeBookRequest;
  edit: TreeEditing | null;
  pageHref: (page: string, node?: string) => string;
  onMoved: (r: TreeBookRequest) => void;
}) {
  const [busy, setBusy] = useState<string>();
  // failed is the last refused write, by the key of the button that sent it,
  // with the findings Jam named.
  const [failed, setFailed] = useState<{ key: string; message: string; findings: BookFinding[] }>();
  const check = stateOf(request.state);
  const errors = (request.state?.errors ?? 0) > 0 || request.findings.some((f) => f.level === "error");
  const building = request.lifecycle === "building";
  const editing = !!edit && edit.session?.id === request.id;
  const others = [...new Set([...(request.state?.conflicts ?? []), ...(request.state?.notAfter ?? [])])].filter((id) => !request.after.includes(id));
  const stale = request.findings.filter((f) => f.code === "stale");
  const listed = request.findings.filter((f) => !(f.code === "stale" && f.node));

  const run = async (key: string, send: () => Promise<TreeBookRequest>) => {
    setBusy(key);
    setFailed(undefined);
    try {
      onMoved(await send());
    } catch (e) {
      setFailed({ key, message: e instanceof Error ? e.message : String(e), findings: e instanceof RequestRefused ? e.findings : [] });
    } finally {
      setBusy(undefined);
    }
  };
  const findingLink = (f: BookFinding) =>
    f.page ? pageHref(f.page, f.node) : undefined;
  // A refused Write after shows by its button, with the edits it names.
  const afterFailed = failed?.key.startsWith("after-") ? failed : undefined;
  return (
    <Stack gap="sm" className="book-panel" component="aside" aria-label="Spec">
      <section>
        <Title order={5}>{request.title || request.id}</Title>
        <Text size="xs" c="dimmed">
          {request.id} · <Anchor component={BooksLink} to={workPath(request.unit || request.id)} size="xs">Work item</Anchor> · version {request.version}
        </Text>
      </section>
      <section>
        <Title order={6}>Spec state</Title>
        <Badge size="sm" variant="light" aria-label="Spec state">{request.lifecycle}</Badge>
      </section>
      <section>
        <Title order={6}>Check</Title>
        <Badge size="sm" variant="light" color={check.color}>{check.text}</Badge>
        {listed.length > 0 && (
          <ul aria-label="Findings">
            {listed.map((f, i) => {
              const to = findingLink(f);
              return (
                <li key={i}>
                  <Text span size="xs" c={f.level === "error" ? "red" : "dimmed"}>{f.level}</Text>{" "}
                  {to ? <Anchor component={BooksLink} to={to} size="sm">{f.message}</Anchor> : <Text span size="sm">{f.message}</Text>}
                  {f.file && <Text span size="xs" c="dimmed" ff="monospace"> {f.file}{f.line ? `:${f.line}` : ""}</Text>}
                </li>
              );
            })}
          </ul>
        )}
      </section>
      {stale.length > 0 && (
        <section>
          <Title order={6}>Changes that no longer apply</Title>
          <Text size="sm">Another change landed on these words. Drop your change, or keep the page as you see it now.</Text>
          <ul aria-label="Stale changes">
            {stale.map((f, i) => {
              const to = f.node ? findingLink(f) : undefined;
              const node = f.node;
              // A stale nav edit names no node, but its book.
              const book = node ? undefined : f.book;
              const page = f.page;
              return (
                <li key={i}>
                  {to ? <Anchor component={BooksLink} to={to} size="sm">{f.message}</Anchor> : <Text span size="sm">{f.message}</Text>}
                  {(node || book) && (
                    <Group gap={6} mt={4}>
                      <Button size="compact-xs" variant="default" loading={busy === `drop-${i}`} disabled={!!busy}
                        onClick={() => void run(`drop-${i}`, () => editTreeRequest(project, request.id, { version: request.version, ops: [node ? { op: "drop", node } : { op: "drop", book }] }))}>
                        Drop this change
                      </Button>
                      {edit && !building && node && page && (
                        <Button size="compact-xs" variant="default" disabled={!!busy} onClick={() => void edit.keepPage(page)}>Keep the page as shown</Button>
                      )}
                    </Group>
                  )}
                </li>
              );
            })}
          </ul>
        </section>
      )}
      {request.changelog && (
        <section>
          <Title order={6}>Changelog</Title>
          <Text size="sm">{request.changelog}</Text>
        </section>
      )}
      <section>
        <Title order={6}>Written after</Title>
        {request.after.length ? <Text size="sm">{request.after.join(", ")}</Text> : <Text size="sm" c="dimmed">None.</Text>}
        {others.length > 0 && (
          <Group gap={6} mt={4}>
            {others.map((id) => (
              <Button key={id} size="compact-xs" variant="default" loading={busy === `after-${id}`} disabled={!!busy}
                onClick={() => void (editing ? edit.writeAfter(id) : run(`after-${id}`, () => editTreeRequest(project, request.id, { version: request.version, ops: [{ op: "fields", after: [...request.after, id] }] })))}>
                Write after {id}
              </Button>
            ))}
          </Group>
        )}
        {afterFailed && (
          <Stack gap={4} mt={4} role="alert" aria-label="Write after refused">
            <Text size="sm" c="red">Jam refused Write after {afterFailed.key.slice("after-".length)}: {afterFailed.message}</Text>
            {afterFailed.findings.length > 0 && (
              <ul aria-label="Refused for">
                {afterFailed.findings.map((f, i) => {
                  const to = findingLink(f);
                  return <li key={i}>{to ? <Anchor component={BooksLink} to={to} size="sm">{f.message}</Anchor> : <Text span size="sm">{f.message}</Text>}</li>;
                })}
              </ul>
            )}
          </Stack>
        )}
      </section>
      <section>
        <Title order={6}>Changes</Title>
        <ChangeList changes={request.changes} href={(c) => (c.page ? pageHref(c.page, c.node) : undefined)} label="Changes" />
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
            {edit.refused && <Text size="sm" c="red" role="alert" mb="xs">{edit.refused.message}</Text>}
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
              {edit && request.moves.includes("edit") && <Button size="xs" variant="default" onClick={() => edit.start(request)}>Edit</Button>}
              {MOVES.filter(({ move: m }) => request.moves.includes(m)).map(({ move: m, label }) => (
                <Button key={m} size="xs" variant={m === "approve" ? "filled" : "default"} loading={busy === m}
                  disabled={!!busy || (m === "approve" && errors)} title={m === "approve" && errors ? "Fix the spec's errors first" : undefined}
                  onClick={() => void run(m, () => moveTreeRequest(project, request.id, m, request.version))}>{label}</Button>
              ))}
            </Group>
          </section>
        )}
      {failed && !afterFailed && <Text size="sm" c="red" role="alert">{failed.message}</Text>}
    </Stack>
  );
}
