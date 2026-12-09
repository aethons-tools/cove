import { Checkbox, Group, Input, NativeSelect, SimpleGrid, TextInput, Textarea } from "@mantine/core";
import type { AssistantSpecChoices, AssistantSpecFields } from "../api/types";

// AssistantValues is the assistant-spec form's state; name is set (and
// shown) only when creating.
export type AssistantValues = AssistantSpecFields;

type Text = "name" | "modelId" | "principal" | "provider" | "providerEnv" | "triageTimeout" | "focusTimeout" | "linksTimeout" | "note";
type Duty = "triage" | "focus" | "links";
const DUTIES: [Duty, string][] = [["triage", "Triage"], ["focus", "Focus"], ["links", "Links"]];
const DEFAULT_TIMEOUT: Record<Duty, string> = { triage: "3s", focus: "10s", links: "3s" };

// AssistantFields is the assistant-spec form body shared by create (with a
// Name) and edit, as the prototype lays it out. Principal choices are
// credential names only, never the subscription pool's.
export function AssistantFields({ value, onChange, choices, create }: {
  value: AssistantValues; onChange: (v: AssistantValues) => void; choices: AssistantSpecChoices; create?: boolean;
}) {
  const text = (k: Text) => (e: { currentTarget: { value: string } }) => onChange({ ...value, [k]: e.currentTarget.value });
  return (
    <SimpleGrid cols={{ base: 1, sm: 2 }}>
      {create && <TextInput label="Name" required autoComplete="off" spellCheck={false} value={value.name ?? ""} onChange={text("name")} />}
      <TextInput label="Model id" description="a small, fast model" required placeholder="claude-haiku-4-5-20251001" spellCheck={false} value={value.modelId} onChange={text("modelId")} />
      <NativeSelect label="Principal credential" description="the credential Jam calls the model with" required value={value.principal} onChange={text("principal")}
        data={[{ value: "", label: "—" }, ...choices.principals]} />
      <NativeSelect label="Provider" required value={value.provider} onChange={text("provider")} data={choices.providers} />
      <Textarea label="Provider env" description="non-secret, one KEY=VALUE per line (e.g. the Vertex region); never credentials" placeholder="KEY=VALUE"
        autosize minRows={2} spellCheck={false} value={value.providerEnv} onChange={text("providerEnv")} />
      <Input.Wrapper label="Duties" description="at least one">
        <Group gap="lg" mt={6}>
          {DUTIES.map(([k, label]) => <Checkbox key={k} label={label} checked={value[k]} onChange={(e) => onChange({ ...value, [k]: e.currentTarget.checked })} />)}
        </Group>
      </Input.Wrapper>
      {DUTIES.map(([k, label]) => {
        const key = `${k}Timeout` as Text;
        return <TextInput key={key} label={`${label} timeout`} description="500ms to 10s" placeholder={DEFAULT_TIMEOUT[k]} spellCheck={false} value={value[key] ?? ""} onChange={text(key)} />;
      })}
      <TextInput label="Note" description="operator hint (≤ 300 bytes)" maxLength={300} spellCheck={false} value={value.note} onChange={text("note")} />
    </SimpleGrid>
  );
}
