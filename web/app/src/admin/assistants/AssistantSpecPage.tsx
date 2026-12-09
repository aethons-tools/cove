import { Anchor, Badge, Card, Group, Loader, SimpleGrid, Stack, Text, Title } from "@mantine/core";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { Link, useLocation, useNavigate, useParams } from "react-router";
import type { ApiError } from "../../api/client";
import { Problem } from "../../Problem";
import type { AssistantSpecDetail } from "../api/types";
import { useConfigEditable } from "../branch/branch";
import { adminApi, nodeHref } from "../paths";
import { ConfirmAction } from "../ui/ConfirmAction";
import { EditForm } from "../ui/EditForm";
import { Facts } from "../ui/Facts";
import { Section } from "../ui/Section";
import { useAdminMutation } from "../ui/useAdminMutation";
import { AssistantFields, type AssistantValues } from "./AssistantFields";
import { assistantsKey, dutyChips, specLinks } from "./AssistantSpecsPage";

const enc = encodeURIComponent;
const mono = (s: string) => <Text span ff="monospace">{s}</Text>;

// AssistantSpecPage is one assistant spec: its model, principal and duties,
// the model-specs that name it, and its editor.
export function AssistantSpecPage() {
  const { name = "" } = useParams();
  const here = useLocation();
  const key = ["admin", "assistant-spec", name];
  const { data, error, isPending } = useQuery<AssistantSpecDetail, ApiError>({ queryKey: key, queryFn: () => adminApi.get(`assistant-specs/${enc(name)}`) });
  if (isPending) return <Loader size="sm" />;
  if (error?.code === "not_found") {
    return <Stack gap="xs"><Title order={2}>Assistant spec not found</Title>
      <Text size="sm">No assistant spec {mono(name)}. <Anchor component={Link} to={nodeHref("config/assistant-specs")}>Back to assistant specs</Anchor></Text></Stack>;
  }
  if (error) return <Problem error={error} here={here.pathname} />;
  return <Spec key={data.name} d={data} dataKey={key} />;
}

function Spec({ d, dataKey }: { d: AssistantSpecDetail; dataKey: unknown[] }) {
  const client = useQueryClient();
  const navigate = useNavigate();
  const f = d.fields;
  const editable = useConfigEditable();
  const save = useAdminMutation((v: AssistantValues) => adminApi.post<AssistantSpecDetail>(`assistant-specs/${enc(d.name)}`, v), {
    invalidate: [assistantsKey], onSuccess: (x) => client.setQueryData(dataKey, x),
  });
  const remove = useAdminMutation(() => adminApi.del(`assistant-specs/${enc(d.name)}`), { invalidate: [assistantsKey], onSuccess: () => void navigate(nodeHref("config/assistant-specs")) });
  const edit = useRef<HTMLDetailsElement>(null);
  const [form, setForm] = useState(0); // bumped by Cancel: the form starts over
  const timeout = (v: string, def: string) => v ? mono(v) : <Text span size="sm" c="dimmed">{def} (default)</Text>;
  return (
    <Stack>
      <Group justify="space-between" wrap="wrap">
        <Group gap="sm" align="baseline">
          <Title order={2}>{d.name}</Title>
          <Text size="sm" c="dimmed">Assistant spec</Text>
        </Group>
        <ConfirmAction label="Delete" confirm={`Delete assistant spec ${d.name}?`} onConfirm={() => remove.mutateAsync(undefined)} />
      </Group>
      <SimpleGrid cols={{ base: 1, md: 2 }}>
        <Section title="Model" sub="what Jam calls, and as whom">
          <Facts rows={[
            ["Model id", mono(f.modelId)],
            ["Principal", <>{mono(f.principal)} <Text span size="sm" c="dimmed">credential name</Text></>],
            ["Provider", mono(f.provider)],
            ["Provider env", d.providerEnvKeys.length ? <Group gap={4}>{d.providerEnvKeys.map((k) => <Badge key={k} size="sm" variant="light" color="gray" tt="none">{k}</Badge>)}</Group> : null, "none"],
            ["Note", f.note || null, "none"],
          ]} />
        </Section>
        <Section title="Duties" sub="what the assistant does, and how long Jam waits for it">
          <Facts rows={[
            ["Duties", dutyChips(d.duties)],
            ["Triage timeout", timeout(f.triageTimeout, "3s")],
            ["Focus timeout", timeout(f.focusTimeout, "10s")],
            ["Links timeout", timeout(f.linksTimeout, "3s")],
          ]} />
        </Section>
      </SimpleGrid>
      <Section title="Used by" sub="model-specs that name this assistant spec">
        {specLinks(d.usedBy) ?? <Text size="sm" c="dimmed">No model-spec names this assistant spec.</Text>}
      </Section>
      {editable && <details ref={edit}>
        <summary style={{ cursor: "pointer" }}>Edit assistant spec</summary>
        <Card withBorder mt="xs"><EditSpec key={JSON.stringify(f) + form} d={d} onSave={(v) => save.mutateAsync(v)}
          onCancel={() => { setForm((n) => n + 1); if (edit.current) edit.current.open = false; }} /></Card>
      </details>}
    </Stack>
  );
}

function EditSpec({ d, onSave, onCancel }: { d: AssistantSpecDetail; onSave: (v: AssistantValues) => Promise<unknown>; onCancel: () => void }) {
  const [v, setV] = useState<AssistantValues>({ ...d.fields });
  return (
    <EditForm submit="Save assistant spec" onSubmit={() => onSave(v)} onCancel={onCancel}>
      <AssistantFields value={v} onChange={setV} choices={d.choices} />
    </EditForm>
  );
}
