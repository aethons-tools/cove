import { Anchor, Badge, Button, Group, Loader, NativeSelect, Stack, Table, Text, TextInput, Title } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { Fragment, useState } from "react";
import { Link, useLocation } from "react-router";
import type { ApiError } from "../../api/client";
import { Problem } from "../../Problem";
import type { CredentialRow, CredentialSaved, CredentialsResponse, CredentialStoreRow, CredentialUse } from "../api/types";
import { adminApi, nodeHref } from "../paths";
import { EditForm } from "../ui/EditForm";
import { Section } from "../ui/Section";
import { useAdminMutation } from "../ui/useAdminMutation";

export const credentialsKey = ["admin", "credentials"];
const enc = encodeURIComponent;

const kindLabel: Record<string, string> = { file: "File", gcp: "Google Secret Manager" };
const statusOf: Record<string, { label: string; color: string }> = {
  ok: { label: "OK", color: "green" },
  missing: { label: "Missing", color: "red" },
  failing: { label: "Failing", color: "red" },
  unused: { label: "Unused", color: "yellow" },
};

// CredentialsPage is Config › Credentials (ui-credentials.md): the secret
// stores, and every credential with the store that supplies it. It never
// shows a value; Set value and + new credential add a version to a writable
// store, live (credentials aren't in the config repo).
export function CredentialsPage() {
  const { data, error, isPending } = useQuery<CredentialsResponse, ApiError>({ queryKey: credentialsKey, queryFn: () => adminApi.get("credentials") });
  const here = useLocation();
  if (isPending) return <Loader size="sm" />;
  if (error) return <Problem error={error} here={here.pathname} />;
  return (
    <Stack>
      <div>
        <Title order={2}>Credentials</Title>
        <Text size="sm" c="dimmed">The secrets Jam uses for agents, and where each value comes from. Values are never shown.</Text>
      </div>
      <Stores stores={data.stores} />
      <Credentials d={data} />
    </Stack>
  );
}

function Stores({ stores }: { stores: CredentialStoreRow[] }) {
  return (
    <Section title="Stores" sub="asked in this order">
      <Table verticalSpacing={6}>
        <Table.Thead>
          <Table.Tr><Table.Th>Name</Table.Th><Table.Th>Kind</Table.Th><Table.Th>Where</Table.Th><Table.Th>Writable</Table.Th><Table.Th>Status</Table.Th></Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {stores.map((s) => (
            <Table.Tr key={s.name}>
              <Table.Td>{s.name}</Table.Td>
              <Table.Td>{kindLabel[s.kind] ?? s.kind}</Table.Td>
              <Table.Td><Text size="sm" ff="monospace">{s.where}</Text></Table.Td>
              <Table.Td>{s.writable ? "Yes" : "No"}</Table.Td>
              <Table.Td>{s.condition
                ? <Stack gap={2}><Badge size="sm" variant="light" color={s.condition.severity === "critical" ? "red" : "yellow"}>{s.condition.summary}</Badge>{s.condition.fix && <Text size="xs" c="dimmed">{s.condition.fix}</Text>}</Stack>
                : s.file_missing
                  ? <Stack gap={2}><Badge size="sm" variant="light" color="gray">File not found</Badge><Text size="xs" c="dimmed">An empty store: a later store can supply its names.</Text></Stack>
                  : <Badge size="sm" variant="light" color="green">OK</Badge>}</Table.Td>
            </Table.Tr>
          ))}
        </Table.Tbody>
      </Table>
    </Section>
  );
}

// open is the row whose form shows: a credential's name, NEW for the new
// credential's, or "" for none.
const NEW = "\u0000new";

function Credentials({ d }: { d: CredentialsResponse }) {
  const [open, setOpen] = useState("");
  const writable = d.stores.filter((s) => s.writable).map((s) => s.name);
  const n = d.credentials.length;
  return (
    <Section title="Credentials" sub={`${n} ${n === 1 ? "credential" : "credentials"}`}>
      <Table verticalSpacing={6}>
        <Table.Thead>
          <Table.Tr><Table.Th>Name</Table.Th><Table.Th>Status</Table.Th><Table.Th>Store</Table.Th><Table.Th>Updated</Table.Th><Table.Th>Used by</Table.Th><Table.Th /></Table.Tr>
        </Table.Thead>
        <Table.Tbody>
          {d.credentials.map((c) => (
            <Fragment key={c.name}>
              <Row c={c} onSet={() => setOpen(c.name)} />
              {open === c.name && (
                <Table.Tr><Table.Td colSpan={6} bg="var(--mantine-color-default-hover)">
                  <SetValue name={c.name} stores={c.store ? [c.store] : writable} onDone={() => setOpen("")} />
                </Table.Td></Table.Tr>
              )}
            </Fragment>
          ))}
          {writable.length > 0 && (open === NEW
            ? <Table.Tr><Table.Td colSpan={6} bg="var(--mantine-color-default-hover)"><SetValue stores={writable} onDone={() => setOpen("")} /></Table.Td></Table.Tr>
            : <Table.Tr><Table.Td colSpan={6}><Anchor component="button" type="button" size="sm" onClick={() => setOpen(NEW)}>+ new credential</Anchor></Table.Td></Table.Tr>)}
        </Table.Tbody>
      </Table>
    </Section>
  );
}

function Row({ c, onSet }: { c: CredentialRow; onSet: () => void }) {
  const st = statusOf[c.status] ?? { label: c.status, color: "gray" };
  return (
    <Table.Tr>
      <Table.Td><Text size="sm" ff="monospace">{c.name}</Text></Table.Td>
      <Table.Td><Badge size="sm" variant="light" color={st.color}>{st.label}</Badge></Table.Td>
      <Table.Td>{c.store || <Text span size="sm" c="dimmed">none</Text>}</Table.Td>
      <Table.Td>{updated(c)}</Table.Td>
      <Table.Td>
        <Group gap={4}>
          {c.used_by.length === 0 ? <Text span size="sm" c="dimmed">nothing yet</Text> : c.used_by.map((u) => <Use key={u.kind + "/" + u.name} u={u} />)}
          {c.exchange && <Text span size="xs" c="dimmed">exchange: {c.exchange}</Text>}
        </Group>
        {c.since_start && <Text size="xs" c="dimmed" title="A new value reaches it only when the Jam restarts">Read at start</Text>}
      </Table.Td>
      <Table.Td>{c.writable && <Button size="compact-xs" variant="default" onClick={onSet} aria-label={`Set value of ${c.name}`}>Set value</Button>}</Table.Td>
    </Table.Tr>
  );
}

// updated is when the value last changed, and its version.
function updated(c: CredentialRow) {
  if (!c.updated && !c.version) return <Text span size="sm" c="dimmed">–</Text>;
  const at = c.updated ? new Date(c.updated).toLocaleString(undefined, { month: "short", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false }) : "";
  return [at, c.version && `v${c.version}`].filter(Boolean).join(" · ");
}

// hrefOf is a use's page; a serve-config key has none.
function hrefOf(u: CredentialUse): string {
  switch (u.kind) {
    case "destination": return nodeHref("config/destinations/" + enc(u.name));
    case "model-spec": return nodeHref("config/model-specs/" + enc(u.name));
    case "assistant-spec": return nodeHref("config/assistant-specs/" + enc(u.name));
    case "connection": return nodeHref("config/tracking");
    case "role": {
      const [project = "", role = ""] = u.name.split("/", 2);
      return role ? nodeHref(`config/projects/${enc(project)}/agents/${enc(role)}`) : "";
    }
  }
  return "";
}

function Use({ u }: { u: CredentialUse }) {
  const href = hrefOf(u);
  const chip = <Badge size="sm" variant="light" color="gray" tt="none" title={u.kind}>{u.name}</Badge>;
  return href ? <Anchor component={Link} to={href}>{chip}</Anchor> : chip;
}

// SetValue is a write-only save of a credential's value: name set for Set
// value, unset for + new credential. The value is sent once and never shown.
function SetValue({ name, stores, onDone }: { name?: string; stores: string[]; onDone: () => void }) {
  const [newName, setNewName] = useState("");
  const [store, setStore] = useState(stores[0] ?? "");
  const [value, setValue] = useState("");
  const save = useAdminMutation(() => adminApi.post<CredentialSaved>(`credentials/${enc(name ?? newName.trim())}`, { store, value }), {
    invalidate: [credentialsKey],
    onSuccess: () => { setValue(""); onDone(); },
  });
  return (
    <EditForm live submit={name ? "Save value" : "Add credential"} onCancel={onDone} onSubmit={() => save.mutateAsync(undefined)}>
      <Group gap="xs" align="end" wrap="wrap">
        {!name && <TextInput label="Name" size="xs" required ff="monospace" value={newName} onChange={(e) => setNewName(e.currentTarget.value)} />}
        <NativeSelect label="Store" size="xs" value={store} onChange={(e) => setStore(e.currentTarget.value)} data={stores} />
        <TextInput label="Value" size="xs" required type="password" autoComplete="off" w={280} placeholder="Paste the new value" value={value} onChange={(e) => setValue(e.currentTarget.value)} />
      </Group>
      <Text size="xs" c="dimmed">
        {name
          ? "Jam adds this as a new version and uses it from the credential's next use. Jam never sends the value back."
          : "Letters, digits, - and _. It shows Unused until the config names it."}
      </Text>
    </EditForm>
  );
}
