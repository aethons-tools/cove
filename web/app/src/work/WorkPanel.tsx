import { Anchor, Badge, Group, Text } from "@mantine/core";
import { Fragment, type ReactNode } from "react";
import { Link } from "react-router";
import { MarkdownView } from "../admin/ui/MarkdownView";
import { ChangeList, changeHref } from "../books/ChangeList";
import type { CardState, UnitCI, UnitWorker, WorkPage, WorkRef, WorkUnit, WorkWorker } from "../api/types";
import { workPath } from "../paths";
import { PRIORITIES } from "./ItemFields";

// when is a worker's start or stop: a local date and time of day.
export const when = (iso: string) =>
  new Date(iso).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });

// STATUS_COLOR is a worker's status colour (as the rail's).
const STATUS_COLOR: Record<CardState, string> = { thinking: "blue", working: "green", waiting: "yellow", idle: "gray", sleeping: "dark" };
// PR_COLOR is a pull request state's chip colour.
const PR_COLOR: Record<string, string> = { open: "green", merged: "violet", closed: "red" };
// SPEC_COLOR is a spec state's chip colour.
const SPEC_COLOR: Record<string, string> = { draft: "gray", proposed: "yellow", approved: "green", building: "blue", applied: "violet", removed: "red" };
// UNIT_STATUS_COLOR is a unit status's chip colour.
export const UNIT_STATUS_COLOR: Record<string, string> = {
  backlog: "gray", todo: "gray", ready: "cyan", "in-progress": "green", "in-review": "blue", "needs-input": "orange", blocked: "red", done: "violet", canceled: "dark",
};
// CI_CHIP is a CI result's chip: its label and colour; none has no chip.
const CI_CHIP: Record<string, { label: string; color: string }> = {
  passing: { label: "passing", color: "green" },
  failing: { label: "failing", color: "red" },
  pending: { label: "running", color: "blue" },
  waiting: { label: "waiting", color: "yellow" },
};

// ItemPanel is a unit of work's Item (work-units.md#the-page): its body,
// priority, labels, owner, lane, parent, the pages it names, each linked to
// it in the Books view, blockers with their statuses, and children, each
// unit linked to its page; then its spec, linked to it in the
// Books view, with the spec's state (specs.md).
export function ItemPanel({ unit: u }: { unit: WorkUnit }) {
  const fields: [string, ReactNode][] = [];
  if (u.priority) fields.push(["Priority", PRIORITIES[u.priority] ?? String(u.priority)]);
  if (u.labels.length) fields.push(["Labels", <Group gap={4} component="span">{u.labels.map((l) => <Badge key={l} size="xs" variant="default" tt="none">{l}</Badge>)}</Group>]);
  if (u.owner) fields.push(["Owner", u.owner]);
  if (u.lane) fields.push(["Lane", u.lane]);
  if (u.parent) fields.push(["Parent", <UnitLink r={u.parent} />]);
  return (
    <>
      <Heading>Item</Heading>
      {u.body ? <MarkdownView>{u.body}</MarkdownView> : <Text size="sm" c="dimmed">No body.</Text>}
      {fields.length > 0 && (
        <dl aria-label="Fields" style={{ margin: "var(--mantine-spacing-xs) 0 0", display: "grid", gridTemplateColumns: "auto 1fr", gap: "2px 12px" }}>
          {fields.map(([name, value]) => (
            <Fragment key={name}>
              <Text component="dt" size="sm" c="dimmed">{name}</Text>
              <Text component="dd" size="sm" m={0}>{value}</Text>
            </Fragment>
          ))}
        </dl>
      )}
      {u.pages.length > 0 && <Pages pages={u.pages} />}
      {u.blockers.length > 0 && <Units label="Blockers" units={u.blockers} />}
      {u.children.length > 0 && <Units label="Children" units={u.children} />}
      <Heading>Spec</Heading>
      {u.spec
        ? (
          <>
            <List label="Spec">
              <Item side={<Badge size="xs" variant="outline" tt="none" color={SPEC_COLOR[u.spec.state] ?? "gray"} aria-label="Spec state">{u.spec.state}</Badge>}>
                {u.spec.url
                  ? <Anchor component={Link} to={u.spec.url} size="sm" title="Open the spec in the Books view">{u.spec.title || u.spec.id}</Anchor>
                  : <Text span size="sm">{u.spec.title || u.spec.id}</Text>}
              </Item>
            </List>
            {u.spec.changes.length > 0 && <ChangeList changes={u.spec.changes} href={(c) => changeHref(u.spec!.url, c)} label="Spec changes" />}
          </>
        )
        : <Text size="sm" c="dimmed">No spec: it changes no books.</Text>}
    </>
  );
}

// UnitLink is another unit, by its key and title, linked to its page.
function UnitLink({ r }: { r: WorkRef }) {
  return <Anchor component={Link} to={workPath(r.key)} size="sm"><b>{r.key}</b>{r.title && ` ${r.title}`}</Anchor>;
}

// Units is a list of other units, each with its status.
function Units({ label, units }: { label: string; units: WorkRef[] }) {
  return (
    <>
      <Text size="xs" c="dimmed" mt="xs">{label}</Text>
      <List label={label}>
        {units.map((r) => (
          <Item key={r.key} side={r.status && <Badge size="xs" variant="light" tt="none" color={UNIT_STATUS_COLOR[r.status] ?? "gray"}>{r.status.replace("-", " ")}</Badge>}>
            <UnitLink r={r} />
          </Item>
        ))}
      </List>
    </>
  );
}

// Pages is the book pages a unit names, each by its title linked to it in
// the Books view; one no page has the id of is its id, not linked.
function Pages({ pages }: { pages: WorkPage[] }) {
  return (
    <>
      <Text size="xs" c="dimmed" mt="xs">Pages</Text>
      <List label="Pages">
        {pages.map((p) => (
          <Item key={p.id}>
            {p.url
              ? <Anchor component={Link} to={p.url} size="sm" title="Open the page in the Books view">{p.title || p.id}</Anchor>
              : <Text span size="sm" c="dimmed" title="No page has this id">{p.title || p.id}</Text>}
          </Item>
        ))}
      </List>
    </>
  );
}

// WorkPanel is a unit of work's Agents and Pull requests. Agents lists the
// current worker first, with its status (status: the rail's, when the rail
// has the unit), then the past workers, newest first; each links to its
// session view when the viewer may open it.
export function WorkPanel({ unit: u, status }: { unit: WorkUnit; status?: WorkWorker }) {
  const workers = [...u.workers.filter((w) => w.current), ...u.workers.filter((w) => !w.current).reverse()];
  return (
    <>
      <Heading>Agents</Heading>
      {workers.length === 0
        ? <Text size="sm" c="dimmed">No agent has worked on it yet.</Text>
        : (
          <List label="Agents">
            {workers.map((w) => (
              <Item key={`${w.session}-${w.started ?? ""}`} side={w.current && status?.id === w.session
                && <Badge size="xs" variant="outline" tt="none" color={STATUS_COLOR[status.state] ?? "gray"}>{status.state}</Badge>}>
                {w.view
                  ? <Anchor component={Link} to={w.view} size="sm" title="Open its session view">{w.label}</Anchor>
                  : <Text span size="sm" c="dimmed">{w.label}</Text>}
                {dates(w) && <Text size="xs" c="dimmed">{dates(w)}</Text>}
              </Item>
            ))}
          </List>
        )}
      <Heading>Pull requests</Heading>
      {u.pullRequests.length === 0
        ? <Text size="sm" c="dimmed">No pull requests yet.</Text>
        : (
          <List label="Pull requests">
            {u.pullRequests.map((p) => (
              <Item key={p.url} side={<Badge size="xs" variant="outline" tt="none" color={PR_COLOR[p.state] ?? "gray"}>{p.state}</Badge>}>
                <Text size="sm">
                  <Anchor href={p.url} target="_blank" rel="noreferrer" inherit>{p.number ? `#${p.number}` : p.url}</Anchor>
                  {p.title && ` ${p.title}`}
                </Text>
                {p.ci && <CI ci={p.ci} />}
              </Item>
            ))}
          </List>
        )}
      <Text size="xs" c="dimmed" mt="sm">Reviews, merges, and closes also post to the log.</Text>
    </>
  );
}

// CI is a pull request's CI result as a chip linked to its checks, a
// failing one followed by the checks that failed; nothing for none.
function CI({ ci }: { ci: UnitCI }) {
  const chip = CI_CHIP[ci.result];
  if (!chip) return null;
  const badge = <Badge size="xs" variant="light" tt="none" color={chip.color} style={{ cursor: ci.link ? "pointer" : undefined }}>{chip.label}</Badge>;
  return (
    <Group gap={6} wrap="nowrap" mt={2}>
      {ci.link
        ? <Anchor href={ci.link} target="_blank" rel="noreferrer" title="Open its checks" lh={1}>{badge}</Anchor>
        : badge}
      {ci.result === "failing" && ci.failed.length > 0 && <Text size="xs" c="dimmed" truncate>{ci.failed.join(", ")}</Text>}
    </Group>
  );
}

// dates is when a worker worked, as far as Jam knows; "" = not known.
function dates(w: UnitWorker): string {
  if (w.current) return w.started ? `Worker now, since ${when(w.started)}` : "Worker now";
  if (w.started && w.stopped) return `${when(w.started)} to ${when(w.stopped)}`;
  if (w.started) return `From ${when(w.started)}`;
  if (w.stopped) return `Until ${when(w.stopped)}`;
  return "";
}

function Heading({ children }: { children: ReactNode }) {
  return <Text component="h3" size="xs" fw={700} c="dimmed" tt="uppercase" m={0} mt="sm" mb={4}>{children}</Text>;
}

function List({ label, children }: { label: string; children: ReactNode }) {
  return <ul aria-label={label} style={{ listStyle: "none", margin: 0, padding: 0 }}>{children}</ul>;
}

function Item({ side, children }: { side?: ReactNode; children: ReactNode }) {
  return (
    <li>
      <Group gap="xs" wrap="nowrap" align="center" py={4}>
        <div style={{ flex: 1, minWidth: 0 }}>{children}</div>
        {side}
      </Group>
    </li>
  );
}
