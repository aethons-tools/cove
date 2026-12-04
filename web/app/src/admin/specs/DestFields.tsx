import { Checkbox, NativeSelect, SimpleGrid, Text, TextInput, Textarea } from "@mantine/core";
import type { DestEndpoint, DestFields as Fields } from "../api/types";
import type { Problems } from "../ui/contextDraft";
import { TypeAhead } from "../ui/TypeAhead";
import { EXPRESSION, inSpecBody, inSpecProblems, outSpecBody, outSpecProblems, seedIn, seedOut, type InDraft, type OutDraft } from "./destDraft";
import { InExprFields, OutExprFields } from "./ExprFields";
import "./destination.css";

// DestValues is the New destination form's state: the destination's fields
// and its one endpoint's, flat (env and allow paths one per line), with
// Identity in's and Apply as's expressions (used when either is expression).
// A destination's page edits it whole (DestinationPage, destDraft.ts).
export type DestValues = {
  name: string; route: string; upstream: string; identityIn: string; apply: string; credName: string; env: string; allowPaths: string;
  note: string; logHeadersIn: string; logHeadersOut: string; git: boolean; inSpec: InDraft | null; outSpec: OutDraft | null;
};

// destProblems are v's expressions' problems, keyed as the grid's
// (endpoints[0].applySpec.template).
export function destProblems(v: DestValues): Problems {
  const out: Problems = {};
  if (v.identityIn === EXPRESSION && v.inSpec) inSpecProblems(v.inSpec, "endpoints[0].identityInSpec.", out);
  if (v.apply === EXPRESSION && v.outSpec) outSpecProblems(v.outSpec, "endpoints[0].applySpec.", out);
  return out;
}

const lines = (s: string) => s.split("\n").map((l) => l.trim()).filter(Boolean);

// destBody is the create body for v: its one endpoint, unnamed (the API
// names a lone unnamed endpoint after the destination); an expression with a
// problem, or a client-env line without =, throws.
export function destBody(v: DestValues): Fields {
  if (Object.keys(destProblems(v)).length > 0) throw new Error("Fix the expression's problems first");
  const inExpr = v.identityIn === EXPRESSION && v.inSpec;
  const outExpr = v.apply === EXPRESSION && v.outSpec;
  const e: DestEndpoint = {
    name: "", subdomain: "", route: v.route, upstream: v.upstream,
    identityIn: inExpr ? "custom" : v.identityIn, identityInSpec: inExpr ? inSpecBody(inExpr) : null,
    apply: outExpr ? "custom" : v.apply, applySpec: outExpr ? outSpecBody(outExpr) : null,
    allowPaths: lines(v.allowPaths), git: v.git, logHeadersIn: v.logHeadersIn, logHeadersOut: v.logHeadersOut,
  };
  const env = lines(v.env).map((l) => {
    const i = l.indexOf("=");
    if (i < 0) throw new Error(`env line "${l}" is not KEY=TEMPLATE`);
    return { key: l.slice(0, i).trim(), template: l.slice(i + 1).trim() };
  });
  return { name: v.name, credName: v.credName, note: v.note, env, endpoints: [e] };
}

// DestFields is the New destination form's body. Choosing expression for
// Identity in or Apply as opens its fields, seeded from the preset it
// replaces, as the endpoints grid's expanded row does.
export function DestFields({ value, onChange, methods }: { value: DestValues; onChange: (v: DestValues) => void; methods: string[] }) {
  const set = <K extends keyof DestValues>(k: K) => (x: DestValues[K]) => onChange({ ...value, [k]: x });
  const text = (k: keyof DestValues) => (e: { currentTarget: { value: string } }) => set(k)(e.currentTarget.value as never);
  const choices = [...methods, EXPRESSION];
  const pickIn = (e: { currentTarget: { value: string } }) => {
    const m = e.currentTarget.value;
    onChange({ ...value, identityIn: m, inSpec: m === EXPRESSION && value.identityIn !== EXPRESSION ? value.inSpec ?? seedIn(value.identityIn) : value.inSpec });
  };
  const pickOut = (e: { currentTarget: { value: string } }) => {
    const m = e.currentTarget.value;
    onChange({ ...value, apply: m, outSpec: m === EXPRESSION && value.apply !== EXPRESSION ? value.outSpec ?? seedOut(value.apply) : value.outSpec });
  };
  const problems = destProblems(value);
  const inExpr = value.identityIn === EXPRESSION && value.inSpec;
  const outExpr = value.apply === EXPRESSION && value.outSpec;
  return (
    <SimpleGrid cols={{ base: 1, sm: 2 }}>
      <TextInput label="Name" required autoComplete="off" value={value.name} onChange={text("name")} />
      <TextInput label="Route" required description="add a subdomain and more endpoints on the destination's page" placeholder="/anthropic/" value={value.route} onChange={text("route")} />
      <TextInput label="Upstream URL" required placeholder="https://api.example.com" value={value.upstream} onChange={text("upstream")} />
      <NativeSelect label="Identity in" description="how an agent presents its identity token" value={value.identityIn} onChange={pickIn} data={choices} />
      <NativeSelect label="Apply as" description="how the credential is sent upstream" value={value.apply} onChange={pickOut} data={choices} />
      {(inExpr || outExpr) && (
        <div className="jam-dest-detail" style={{ gridColumn: "1 / -1", paddingLeft: 0 }}>
          <div>
            {inExpr && <>
              <Text size="sm" fw={600}>Identity in expression</Text>
              <InExprFields spec={inExpr} label="identity in" on set={(k, x) => set("inSpec")({ ...inExpr, [k]: x })} err={(k) => problems[`endpoints[0].identityInSpec.${k}`]} />
            </>}
          </div>
          <div>
            {outExpr && <>
              <Text size="sm" fw={600}>Apply as expression</Text>
              <OutExprFields spec={outExpr} label="apply as" on set={(k, x) => set("outSpec")({ ...outExpr, [k]: x })} err={(k) => problems[`endpoints[0].applySpec.${k}`]} />
            </>}
          </div>
        </div>
      )}
      <TypeAhead label="Default credential" description="cred-name; a role can map its own" kind="credentials" value={value.credName} onChange={set("credName")} />
      <Textarea label="Client env" autosize minRows={2} spellCheck={false} placeholder="GH_HOST={host}" value={value.env} onChange={text("env")}
        description={<>one KEY=TEMPLATE per line; placeholders {"{url} {base} {host} {token} {host:<endpoint>} {url:<endpoint>}"}. Leave empty for the route's legacy default (/anthropic/, /git/).{value.route === "/git/" && !value.env && " Adding env here drops /git/'s implied git routing — tick “Route git” to keep it."}</>} />
      <Textarea label="Allowed paths" autosize minRows={2} spellCheck={false} placeholder="/v1/projects/my-project/locations/us-east5/publishers/anthropic/models/*:streamRawPredict" value={value.allowPaths} onChange={text("allowPaths")}
        description="one path.Match pattern per line, matched against the path after the route (* never crosses /); anything else is refused 403. Leave empty to allow any path." />
      <TextInput label="Note" description="shown to agents granted this destination — how to use it (≤ 300 bytes)" maxLength={300} value={value.note} onChange={text("note")} />
      <NativeSelect label="Log incoming headers" description="troubleshooting; secrets always redacted" value={value.logHeadersIn} onChange={text("logHeadersIn")} data={["none", "examined", "all"]} />
      <NativeSelect label="Log outgoing headers" description="troubleshooting; secrets always redacted" value={value.logHeadersOut} onChange={text("logHeadersOut")} data={["none", "changed", "all"]} />
      <Checkbox label="Route git" description="agents send git for the upstream host (e.g. https://github.com/) through this route" checked={value.git} onChange={(e) => set("git")(e.currentTarget.checked)} />
    </SimpleGrid>
  );
}
