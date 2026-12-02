import { NativeSelect, Text, TextInput } from "@mantine/core";
import { ENCODINGS, type InDraft, type OutDraft } from "./destDraft";

const dim = (s: string) => <span className="dim">{s}</span>;
const bad = (msg?: string) => (msg ? <Text span size="xs" c="red">{msg}</Text> : undefined);

// ExprField is one field of an endpoint's expanded row (and of the New
// destination form's expressions): a select when choices are given, else
// a monospace input; read-only text unless on. Its label is "text, label".
export function ExprField({ text, label, value, on, set, err, choices }: {
  text: string; label: string; value: string; on: boolean; set: (v: string) => void; err?: string; choices?: readonly string[];
}) {
  return (
    <div className="field">
      <Text size="xs" c="dimmed">{text}</Text>
      {on && choices
        ? <NativeSelect size="xs" aria-label={`${text}, ${label}`} data={[...choices]} value={value} error={err} onChange={(e) => set(e.currentTarget.value)} />
        : on
          ? <TextInput size="xs" aria-label={`${text}, ${label}`} value={value} error={err} onChange={(e) => set(e.currentTarget.value)}
              styles={{ input: { fontFamily: "var(--mantine-font-family-monospace)" } }} />
          : <><Text size="sm" ff="monospace" className="ro">{value || dim("—")}</Text>{bad(err)}</>}
    </div>
  );
}

// InExprFields / OutExprFields are an Identity in / Apply as expression's
// fields; err(k) is field k's problem (header, template, …).
export function InExprFields({ spec, label, on, set, err }: {
  spec: InDraft; label: string; on: boolean; set: (k: keyof InDraft, v: string) => void; err: (k: keyof InDraft) => string | undefined;
}) {
  return <>
    <ExprField text="Header" label={label} value={spec.header} on={on} set={(v) => set("header", v)} err={err("header")} />
    <ExprField text="Prefixes, comma-separated" label={label} value={spec.prefixes} on={on} set={(v) => set("prefixes", v)} err={err("prefixes")} />
    <ExprField text="Encoding" label={label} value={spec.encoding} on={on} set={(v) => set("encoding", v)} err={err("encoding")} choices={ENCODINGS} />
  </>;
}

export function OutExprFields({ spec, label, on, set, err }: {
  spec: OutDraft; label: string; on: boolean; set: (k: keyof OutDraft, v: string) => void; err: (k: keyof OutDraft) => string | undefined;
}) {
  return <>
    <ExprField text="Header" label={label} value={spec.header} on={on} set={(v) => set("header", v)} err={err("header")} />
    <ExprField text="Template, with {cred} once" label={label} value={spec.template} on={on} set={(v) => set("template", v)} err={err("template")} />
    <ExprField text="Encoding" label={label} value={spec.encoding} on={on} set={(v) => set("encoding", v)} err={err("encoding")} choices={ENCODINGS} />
    <ExprField text="Basic user" label={label} value={spec.basicUser} on={on} set={(v) => set("basicUser", v)} err={err("basicUser")} />
  </>;
}
