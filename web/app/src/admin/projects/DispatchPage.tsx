import { Anchor, Badge, Box, Card, Group, Loader, NativeSelect, Progress, Stack, Table, Text, TextInput, Title } from "@mantine/core";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { Link, useLocation, useParams } from "react-router";
import type { ApiError } from "../../api/client";
import { ago } from "../../account/ConnectedApps";
import { Problem } from "../../Problem";
import type { DispatchConfig, DispatchSave, DispatchStates, ProjectDispatch } from "../api/types";
import { useConfigEditable } from "../branch/branch";
import { adminApi, nodeHref } from "../paths";
import { ConfirmAction } from "../ui/ConfirmAction";
import { EditForm } from "../ui/EditForm";
import { Facts } from "../ui/Facts";
import { Section } from "../ui/Section";
import { useAdminMutation } from "../ui/useAdminMutation";

const enc = encodeURIComponent;

// The state rows, in a ticket's order; GitHub has no done label (done
// closes the issue).
const STATE_ROWS: [keyof DispatchStates, string, string][] = [
  ["ready", "ready", "Ready state"], ["inProgress", "in progress", "In progress"], ["inReview", "in review", "In review"],
  ["needsInput", "needs input", "Needs input"], ["blocked", "blocked", "Blocked"], ["done", "done", "Done"],
];

// DEFAULT_STATES is a new tracker's state map by kind, as the server fills it.
const DEFAULT_STATES: Record<string, DispatchStates> = {
  linear: { ready: "Todo", inProgress: "In Progress", inReview: "In Review", needsInput: "Needs Input", blocked: "Blocked", done: "Done" },
  github: { ready: "status:ready", inProgress: "status:in-progress", inReview: "status:in-review", needsInput: "status:needs-input", blocked: "status:blocked", done: "" },
};

// whose is name's possessive: donuts', acme's.
const whose = (name: string) => name + (name.endsWith("s") ? "'" : "'s");

const dispatchKey = (p: string) => ["admin", "project", p, "dispatch"];

// DispatchPage is a project's Dispatch: how its Requisitioner raises ticket
// agents (tracker, role, caps, poll, webhooks, labels, states), the ticket
// agents now running, and, on a branch, setting it up, editing it or
// turning it off.
export function DispatchPage() {
  const { project = "" } = useParams();
  const here = useLocation();
  const { data, error, isPending } = useQuery<ProjectDispatch, ApiError>({
    queryKey: dispatchKey(project), queryFn: () => adminApi.get(`projects/${enc(project)}/requisitioner`),
  });
  if (isPending) return <Loader size="sm" />;
  if (error?.code === "not_found") {
    return (
      <Stack gap="xs">
        <Title order={2}>Project not found</Title>
        <Text size="sm">No project <Text span ff="monospace">{project}</Text>. <Anchor component={Link} to={nodeHref("config/projects")}>Back to projects</Anchor></Text>
      </Stack>
    );
  }
  if (error) return <Problem error={error} here={here.pathname} />;
  return <Dispatch key={data.project} d={data} />;
}

function Dispatch({ d }: { d: ProjectDispatch }) {
  const p = d.project;
  const client = useQueryClient();
  const editable = useConfigEditable();
  const [editing, setEditing] = useState(false);
  const write = useAdminMutation((v: { body?: DispatchSave; del?: boolean }) => {
    const url = `projects/${enc(p)}/requisitioner`;
    return v.del ? adminApi.del<ProjectDispatch>(url) : adminApi.put<ProjectDispatch>(url, v.body);
  }, { onSuccess: (r) => { client.setQueryData(dispatchKey(p), r); setEditing(false); } });
  const c = d.config;
  return (
    <Stack>
      <div>
        <Title order={2}>Dispatch</Title>
        <Text size="sm" c="dimmed">how Jam raises agents for {whose(p)} ready tickets</Text>
      </div>
      {editing && editable
        ? <DispatchForm d={d} onSave={(body) => write.mutateAsync({ body })} onCancel={() => setEditing(false)} />
        : c
          ? <>
            <Tracker d={d} c={c} />
            <States c={c} />
            <Tickets d={d} />
            {editable && (
              <Group gap="xs">
                <EditButton label="Edit" onClick={() => setEditing(true)} />
                <ConfirmAction label="Turn off" confirm={`Turn off dispatch for ${p}? Ticket agents already running carry on.`}
                  onConfirm={() => write.mutateAsync({ del: true })} />
              </Group>
            )}
          </>
          : <>
            <Card withBorder radius="md"><Text c="dimmed">Jam raises no agents for {whose(p)} tickets.</Text></Card>
            {editable && <Group><EditButton label="Set up dispatch" onClick={() => setEditing(true)} /></Group>}
          </>}
    </Stack>
  );
}

function EditButton({ label, onClick }: { label: string; onClick: () => void }) {
  return <Anchor component="button" type="button" size="sm" data-action="edit" onClick={onClick}>{label}</Anchor>;
}

const unknown = "not known";

function Tracker({ d, c }: { d: ProjectDispatch; c: DispatchConfig }) {
  const s = d.status;
  const github = c.connectionKind === "github";
  const running: ReactNode = (
    <Group gap="sm" wrap="nowrap">
      <span>{s ? `${s.running} of ${s.cap}` : <Text span c="dimmed" size="sm">{unknown} of {c.maxConcurrent}</Text>}</span>
      {s && s.cap > 0 && <Progress value={Math.min(100, (100 * s.running) / s.cap)} w={120} size="sm" aria-label="running of the cap" />}
      {d.jamWide && <Text span size="xs" c="dimmed">Jam-wide {d.jamWide.running} of {d.jamWide.maxConcurrent}</Text>}
    </Group>
  );
  const poll: ReactNode = (
    <span>
      every {s?.pollInterval || c.pollInterval || c.defaultPoll}
      {s?.lastPoll ? <>, last <b>{ago(s.lastPoll)}</b></> : <Text span c="dimmed" size="sm">, last poll {unknown}</Text>}
      {s?.lastResult && <Text span size="sm" c={s.lastResult === "ok" ? "green" : "red"}> · {s.lastResult}</Text>}
    </span>
  );
  const hooks: ReactNode | null = s?.webhooks
    ? <Group gap={6} wrap="nowrap">
      <Box w={8} h={8} style={{ borderRadius: "50%" }} bg={s.webhooks === "healthy" ? "green" : s.webhooks === "off" ? "gray" : "orange"} />
      <Text span size="sm" c={s.webhooks === "healthy" ? "green" : undefined}>{s.webhooks}</Text>
    </Group>
    : null;
  return (
    <Section title="Tracker" actions={<Text size="sm" c="dimmed">from projects/{d.project}/project.yml</Text>}>
      <Facts rows={[
        ["Tracker", <>{github ? "GitHub repo" : "Linear team"} <b>{github ? c.repo : c.team}</b> <Text span ff="monospace" size="xs" c="dimmed">via {c.connection}</Text></>],
        ["Role", <Anchor component={Link} size="sm" to={nodeHref(`config/projects/${enc(d.project)}/agents/${enc(c.role)}`)}>{c.role}</Anchor>],
        ["Running", running],
        ["Poll", poll],
        ["Webhooks", hooks, unknown],
        ["Pull requests", c.pullRequests ? <Text span ff="monospace" size="sm">{c.pullRequests}</Text> : null, c.connectionKind !== "linear" ? `the tracker's, ${c.connection}` : "none"],
        ["Labels", <Group gap={6}>
          <Badge variant="light" color="gray">{c.dispatchLabel || "dispatch:"}</Badge><Text span size="sm">gates ·</Text>
          {c.classLabel ? <><Badge variant="light" color="gray">{c.classLabel}</Badge><Text span size="sm">class</Text></> : <Text span size="sm" c="dimmed">no class label</Text>}
        </Group>],
      ]} />
    </Section>
  );
}

function States({ c }: { c: DispatchConfig }) {
  const github = c.connectionKind === "github";
  return (
    <Section title="States">
      <Table>
        <Table.Tbody>
          {STATE_ROWS.map(([k, label]) => (
            <Table.Tr key={k}>
              <Table.Td w={150}><Text size="sm" c="dimmed">{label}</Text></Table.Td>
              <Table.Td>{k === "done" && github ? <Text size="sm" c="dimmed">closes the issue</Text> : <Text size="sm">{c.states[k]}</Text>}</Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Section>
  );
}

// howLong renders how long ago iso was as a span of time ("40 min", "3 h").
function howLong(iso: string, now = Date.now()): string {
  const min = Math.max(0, Math.round((now - new Date(iso).getTime()) / 60_000));
  if (min < 60) return `${min} min`;
  if (min < 48 * 60) return `${Math.round(min / 60)} h`;
  return `${Math.round(min / (24 * 60))} days`;
}

function Tickets({ d }: { d: ProjectDispatch }) {
  const short = (id: string) => (id.length > 12 ? id.slice(0, 11) + "…" : id);
  return (
    <Section title="Ticket agents now">
      {!d.status
        ? <Text size="sm" c="dimmed">{unknown}: Jam isn't running this project's dispatch yet.</Text>
        : d.tickets.length === 0
          ? <Text size="sm" c="dimmed">No ticket agents running.</Text>
          : (
            <Table>
              <Table.Thead><Table.Tr><Table.Th>Ticket</Table.Th><Table.Th>Title</Table.Th><Table.Th>Agent</Table.Th><Table.Th>Since</Table.Th></Table.Tr></Table.Thead>
              <Table.Tbody>
                {d.tickets.map((t) => (
                  <Table.Tr key={t.ticket}>
                    <Table.Td>{t.url ? <Anchor href={t.url} target="_blank" rel="noreferrer" size="sm">{t.ticket}</Anchor> : t.ticket}</Table.Td>
                    <Table.Td>{t.title}</Table.Td>
                    <Table.Td><Anchor component={Link} size="sm" to={nodeHref("agents/" + enc(t.agent))} title={t.agent}>{t.role ? `${t.role} · ` : ""}{short(t.agent)}</Anchor></Table.Td>
                    <Table.Td>{howLong(t.since)}</Table.Td>
                  </Table.Tr>
                ))}
              </Table.Tbody>
            </Table>
          )}
    </Section>
  );
}

// DispatchForm sets up or edits the block: Connection, Team or Repo, Role
// and Max concurrent, then the fields with defaults.
function DispatchForm({ d, onSave, onCancel }: { d: ProjectDispatch; onSave: (b: DispatchSave) => Promise<unknown>; onCancel: () => void }) {
  const c = d.config;
  const kindOf = (name: string) => d.connections.find((x) => x.name === name)?.kind ?? "linear";
  const [connection, setConnection] = useState(c?.connection ?? d.connections[0]?.name ?? "");
  const kind = kindOf(connection);
  const [tracker, setTracker] = useState(c ? (c.connectionKind === "github" ? c.repo : c.team) : "");
  const [role, setRole] = useState(c?.role ?? d.roles[0] ?? "");
  const [max, setMax] = useState(c ? String(c.maxConcurrent) : "");
  const [poll, setPoll] = useState(c?.pollInterval ?? "");
  const [prs, setPrs] = useState(c?.pullRequests ?? "");
  const [dispatchLabel, setDispatchLabel] = useState(c?.dispatchLabel ?? "dispatch:");
  const [classLabel, setClassLabel] = useState(c?.classLabel ?? "class:");
  const [states, setStates] = useState<DispatchStates>(c?.states ?? DEFAULT_STATES[kind]!);
  const pickConnection = (name: string) => {
    if (kindOf(name) !== kind) { // a new kind starts from its states and its own team or repo
      setStates(c && c.connectionKind === kindOf(name) ? c.states : DEFAULT_STATES[kindOf(name)]!);
      setTracker(c && c.connectionKind === kindOf(name) ? (kindOf(name) === "github" ? c.repo : c.team) : "");
    }
    setConnection(name);
  };
  const save = () => onSave({
    connection, role, maxConcurrent: Number(max), pollInterval: poll.trim(), pullRequests: prs,
    dispatchLabel, classLabel, states, ...(kind === "github" ? { repo: tracker } : { team: tracker }),
  });
  const github = kind === "github";
  const narrow = { maw: 360 };
  const below = { inputWrapperOrder: ["label", "input", "description", "error"] as ("label" | "input" | "description" | "error")[] };
  const small = { styles: { input: { maxWidth: 120 } } };
  return (
    <Section title={c ? "Edit dispatch" : "Set up dispatch"}>
      <EditForm submit="Save" onSubmit={save} onCancel={onCancel}>
        <NativeSelect label="Connection" {...narrow} value={connection} onChange={(e) => pickConnection(e.currentTarget.value)}
          data={d.connections.length ? d.connections.map((x) => ({ value: x.name, label: `${x.name} (${x.kind})` })) : [{ value: "", label: "no linear or github connection" }]} />
        <TextInput label={github ? "Repo" : "Team"} {...narrow} {...below} required value={tracker} onChange={(e) => setTracker(e.currentTarget.value)}
          description={github ? "owner/name" : "a GitHub connection asks for a repo, owner/name"} />
        <NativeSelect label="Role" {...narrow} value={role} onChange={(e) => setRole(e.currentTarget.value)} data={d.roles.length ? d.roles : [{ value: "", label: "the project has no roles" }]} />
        <TextInput label="Max concurrent" {...small} {...below} required inputMode="numeric" value={max} onChange={(e) => setMax(e.currentTarget.value)}
          description="the role's Max ephemeral wins when it is set" />
        <TextInput label="Poll interval" {...small} placeholder={c?.defaultPoll ?? "30s"} value={poll} onChange={(e) => setPoll(e.currentTarget.value)} />
        <NativeSelect label="Pull requests" {...narrow} value={prs} onChange={(e) => setPrs(e.currentTarget.value)}
          data={[{ value: "", label: kind !== "linear" ? "— the tracker's —" : "— none —" }, ...d.connections.filter((x) => x.kind === "github" || x.kind === "gitlab").map((x) => ({ value: x.name, label: `${x.name} (${x.kind})` }))]} />
        <TextInput label="Dispatch label" maw={200} value={dispatchLabel} onChange={(e) => setDispatchLabel(e.currentTarget.value)} />
        <TextInput label="Class label" maw={200} value={classLabel} onChange={(e) => setClassLabel(e.currentTarget.value)} />
        {STATE_ROWS.filter(([k]) => !(github && k === "done")).map(([k, , label]) => (
          <TextInput key={k} label={label} maw={240} value={states[k]} onChange={(e) => { const v = e.currentTarget.value; setStates((s) => ({ ...s, [k]: v })); }} />
        ))}
      </EditForm>
    </Section>
  );
}
