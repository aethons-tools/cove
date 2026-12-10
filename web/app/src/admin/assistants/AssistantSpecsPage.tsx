import { Anchor, Badge, Card, Group, Loader, Stack, Text, Title } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import type { ApiError } from "../../api/client";
import { Problem } from "../../Problem";
import type { AssistantSpecsResponse, Created } from "../api/types";
import { useConfigEditable } from "../branch/branch";
import { adminApi, nodeHref } from "../paths";
import { ConfirmAction } from "../ui/ConfirmAction";
import { DataTable } from "../ui/DataTable";
import { EditForm } from "../ui/EditForm";
import { useAdminMutation } from "../ui/useAdminMutation";
import { AssistantFields, type AssistantValues } from "./AssistantFields";

export const assistantsKey = ["admin", "assistant-specs"];
const enc = encodeURIComponent;
const mono = (s: string) => <Text size="sm" ff="monospace">{s}</Text>;

// specLinks are the model-specs that name an assistant spec, as links.
export const specLinks = (names: string[]) => names.length
  ? <Group gap={6}>{names.map((n) => <Anchor key={n} component={Link} to={nodeHref("config/model-specs/" + enc(n))} size="sm" ff="monospace">{n}</Anchor>)}</Group>
  : null;

// dutyChips are an assistant spec's duties that are on.
export const dutyChips = (duties: string[]) => <Group gap={4}>{duties.map((d) => <Badge key={d} size="sm" variant="light" tt="none">{d}</Badge>)}</Group>;

// AssistantSpecsPage is Config › Assistant Specs: the session assistants a
// model-spec can name, and New assistant spec.
export function AssistantSpecsPage() {
  const { data, error, isPending } = useQuery<AssistantSpecsResponse, ApiError>({ queryKey: assistantsKey, queryFn: () => adminApi.get("assistant-specs") });
  const here = useLocation();
  if (isPending) return <Loader size="sm" />;
  if (error) return <Problem error={error} here={here.pathname} />;
  return <Specs d={data} />;
}

function Specs({ d }: { d: AssistantSpecsResponse }) {
  const navigate = useNavigate();
  const editable = useConfigEditable();
  const [v, setV] = useState<AssistantValues>({ ...d.new, name: "" });
  const create = useAdminMutation(() => adminApi.post<Created>("assistant-specs", v), { invalidate: [assistantsKey], onSuccess: (c) => void navigate(nodeHref(c.path)) });
  const remove = useAdminMutation((name: string) => adminApi.del(`assistant-specs/${enc(name)}`), { invalidate: [assistantsKey] });
  return (
    <Stack>
      <div>
        <Title order={2}>Assistant specs</Title>
        <Text size="sm" c="dimmed">The session assistants a model-spec can give its roles' sessions; open one to edit it</Text>
      </div>
      {editable && <details>
        <summary style={{ cursor: "pointer" }}>New assistant spec</summary>
        <Card withBorder mt="xs">
          <EditForm submit="Create assistant spec" onSubmit={() => create.mutateAsync(undefined)}>
            <AssistantFields value={v} onChange={setV} choices={d.choices} create />
          </EditForm>
        </Card>
      </details>}
      <DataTable rows={d.specs} rowKey={(s) => s.name} empty="No assistant specs." columns={[
        { key: "n", label: "Name", render: (s) => <Anchor component={Link} to={nodeHref("config/assistant-specs/" + enc(s.name))} fw={600} ff="monospace">{s.name}</Anchor> },
        { key: "m", label: "Model", render: (s) => mono(s.modelId) },
        { key: "p", label: "Provider", render: (s) => mono(s.provider) },
        { key: "d", label: "Duties", render: (s) => dutyChips(s.duties) },
        { key: "u", label: "Used by", render: (s) => specLinks(s.usedBy) ?? <Text span size="sm" c="dimmed">none</Text> },
        { key: "x", label: "", render: (s) => <ConfirmAction label="Delete" confirm={`Delete assistant spec ${s.name}?`} onConfirm={() => remove.mutateAsync(s.name)} /> },
      ]} />
    </Stack>
  );
}
