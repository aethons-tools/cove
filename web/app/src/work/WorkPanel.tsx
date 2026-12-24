import { Anchor, Badge, Group, Text } from "@mantine/core";
import type { ReactNode } from "react";
import { Link } from "react-router";
import { ChangeList, changeHref } from "../books/ChangeList";
import type { CardState, UnitCI, UnitWorker, WorkUnit, WorkWorker } from "../api/types";

// when is a worker's start or stop: a local date and time of day.
export const when = (iso: string) =>
  new Date(iso).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit" });

// STATUS_COLOR is a worker's status colour (as the rail's).
const STATUS_COLOR: Record<CardState, string> = { thinking: "blue", working: "green", waiting: "yellow", idle: "gray", sleeping: "dark" };
// PR_COLOR is a pull request state's chip colour.
const PR_COLOR: Record<string, string> = { open: "green", merged: "violet", closed: "red" };
// SPEC_COLOR is a spec state's chip colour.
const SPEC_COLOR: Record<string, string> = { draft: "gray", proposed: "yellow", approved: "green", building: "blue", applied: "violet", removed: "red" };
// CI_CHIP is a CI result's chip: its label and colour; none has no chip.
const CI_CHIP: Record<string, { label: string; color: string }> = {
  passing: { label: "passing", color: "green" },
  failing: { label: "failing", color: "red" },
  pending: { label: "running", color: "blue" },
  waiting: { label: "waiting", color: "yellow" },
};

// WorkPanel is a unit of work's Spec, Agents and Pull requests. Spec is its
// spec, linked to it in the Books view, with the spec's state (specs.md).
// Agents lists the current worker first, with its status (status: the
// rail's, when the rail has the unit), then the past workers, newest first;
// each links to its session view when the viewer may open it.
export function WorkPanel({ unit: u, status }: { unit: WorkUnit; status?: WorkWorker }) {
  const workers = [...u.workers.filter((w) => w.current), ...u.workers.filter((w) => !w.current).reverse()];
  return (
    <>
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
