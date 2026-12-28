import { Anchor, Box, Card, Group, Loader, NativeSelect, Progress, Stack, Table, Text, TextInput, Title } from "@mantine/core";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { Link, useLocation, useParams } from "react-router";
import type { ApiError } from "../../api/client";
import { ago } from "../../account/ConnectedApps";
import { Problem } from "../../Problem";
import type { DispatchConfig, DispatchSave, ProjectDispatch } from "../api/types";
import { useConfigEditable } from "../branch/branch";
import { adminApi, nodeHref } from "../paths";
import { ConfirmAction } from "../ui/ConfirmAction";
import { EditForm } from "../ui/EditForm";
import { Facts } from "../ui/Facts";
import { Section } from "../ui/Section";
import { useAdminMutation } from "../ui/useAdminMutation";

const enc = encodeURIComponent;

// whose is name's possessive: donuts', acme's.
const whose = (name: string) => name + (name.endsWith("s") ? "'" : "'s");

const dispatchKey = (p: string) => ["admin", "project", p, "dispatch"];

// DispatchPage is a project's Dispatch: how its Requisitioner raises ticket
// agents for its units (role, caps, poll, pull requests, webhooks), the
// ticket agents now running, and, on a branch, setting it up, editing it or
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
        <Text size="sm" c="dimmed">how Jam raises agents for {whose(p)} ready units</Text>
      </div>
      {editing && editable
        ? <DispatchForm d={d} onSave={(body) => write.mutateAsync({ body })} onCancel={() => setEditing(false)} />
        : c
          ? <>
            <Requisitioner d={d} c={c} />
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
            <Card withBorder radius="md"><Text c="dimmed">Jam raises no agents for {whose(p)} units.</Text></Card>
            {editable && <Group><EditButton label="Set up dispatch" onClick={() => setEditing(true)} /></Group>}
          </>}
    </Stack>
  );
}

function EditButton({ label, onClick }: { label: string; onClick: () => void }) {
  return <Anchor component="button" type="button" size="sm" data-action="edit" onClick={onClick}>{label}</Anchor>;
}

const unknown = "not known";

function Requisitioner({ d, c }: { d: ProjectDispatch; c: DispatchConfig }) {
  const s = d.status;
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
      {s?.lastPoll ? <>, last <b>{ago(s.lastPoll)}</b></> : <Text span c="dimmed" size="sm">, last pass {unknown}</Text>}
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
    <Section title="Requisitioner" actions={<Text size="sm" c="dimmed">from projects/{d.project}/project.yml</Text>}>
      <Facts rows={[
        ["Role", <Anchor component={Link} size="sm" to={nodeHref(`config/projects/${enc(d.project)}/agents/${enc(c.role)}`)}>{c.role}</Anchor>],
        ["Running", running],
        ["Poll", poll],
        ["Pull requests", c.pullRequests
          ? <><Text span ff="monospace" size="sm">{c.pullRequests}</Text>{c.gitlabUrl && <Text span size="xs" c="dimmed"> on {c.gitlabUrl}</Text>}</>
          : null, "none"],
        ["Webhooks", hooks, unknown],
      ]} />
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

// DispatchForm sets up or edits the block: Role and Max concurrent, then
// the optional fields.
function DispatchForm({ d, onSave, onCancel }: { d: ProjectDispatch; onSave: (b: DispatchSave) => Promise<unknown>; onCancel: () => void }) {
  const c = d.config;
  const [role, setRole] = useState(c?.role ?? d.roles[0] ?? "");
  const [max, setMax] = useState(c ? String(c.maxConcurrent) : "");
  const [poll, setPoll] = useState(c?.pollInterval ?? "");
  const [prs, setPrs] = useState(c?.pullRequests ?? "");
  const [gitlabUrl, setGitlabUrl] = useState(c?.gitlabUrl ?? "");
  const gitlab = d.connections.find((x) => x.name === prs)?.kind === "gitlab";
  const save = () => onSave({
    role, maxConcurrent: Number(max), pollInterval: poll.trim(), pullRequests: prs, gitlabUrl: gitlab ? gitlabUrl.trim() : "",
  });
  const narrow = { maw: 360 };
  const below = { inputWrapperOrder: ["label", "input", "description", "error"] as ("label" | "input" | "description" | "error")[] };
  const small = { styles: { input: { maxWidth: 120 } } };
  return (
    <Section title={c ? "Edit dispatch" : "Set up dispatch"}>
      <EditForm submit="Save" onSubmit={save} onCancel={onCancel}>
        <NativeSelect label="Role" {...narrow} value={role} onChange={(e) => setRole(e.currentTarget.value)} data={d.roles.length ? d.roles : [{ value: "", label: "the project has no roles" }]} />
        <TextInput label="Max concurrent" {...small} {...below} required inputMode="numeric" value={max} onChange={(e) => setMax(e.currentTarget.value)}
          description="the role's Max ephemeral wins when it is set" />
        <TextInput label="Poll interval" {...small} placeholder={c?.defaultPoll ?? "30s"} value={poll} onChange={(e) => setPoll(e.currentTarget.value)} />
        <NativeSelect label="Pull requests" {...narrow} value={prs} onChange={(e) => setPrs(e.currentTarget.value)}
          data={[{ value: "", label: "— none —" }, ...d.connections.map((x) => ({ value: x.name, label: `${x.name} (${x.kind})` }))]} />
        {gitlab && (
          <TextInput label="GitLab URL" {...narrow} {...below} placeholder="https://gitlab.com" value={gitlabUrl} onChange={(e) => setGitlabUrl(e.currentTarget.value)}
            description="the GitLab instance the connection reads pull requests on" />
        )}
      </EditForm>
    </Section>
  );
}
