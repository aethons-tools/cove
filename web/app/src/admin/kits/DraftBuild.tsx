import { Alert, Button, Code, Group, ScrollArea, Stack, Text } from "@mantine/core";
import { useEffect, useRef, useState } from "react";
import { adminApi } from "../paths";
import type { DraftView } from "../api/types";
import { Cancelled } from "../ui/cancelled";
import { Section } from "../ui/Section";

const enc = encodeURIComponent;

// DraftBuildView is a test build as GET/POST …/draft/build answer it
// (jam.KitDraftBuild's JSON, the fields the card reads): its log from
// log_from to log_end.
export type DraftBuildView = {
  id?: string; state: "running" | "succeeded" | "failed" | "unknown"; tree?: string; tag?: string; digest?: string; error?: string;
  current: boolean; log: string; log_from: number; log_end: number; log_skipped?: boolean;
};

// POLL_BUILD_MS is how often a running build's log is fetched.
export const POLL_BUILD_MS = 1000;

// DraftBuild is the Build card: a test build of the draft as saved, its
// log while it runs, and its result. guard asks before dropping the
// editor's unsaved text (it throws Cancelled when the person says no).
export function DraftBuild({ kit, d, guard }: { kit: string; d: DraftView; guard: () => Promise<void> }) {
  const url = `kits/${enc(kit)}/draft/build`;
  const [b, setB] = useState<DraftBuildView | null>(null);
  const [log, setLog] = useState("");
  const [err, setErr] = useState("");
  const [busy, setBusy] = useState(false);
  // end is the log offset the next poll reads from.
  const end = useRef(0);
  // acted is whether a Build or Cancel has answered: the opening read, if
  // it answers later, is older and dropped.
  const acted = useRef(false);
  const show = (v: DraftBuildView) => {
    setB(v);
    setLog((v.log_skipped ? "…\n" : "") + v.log);
    end.current = v.log_end;
  };

  // On opening, the branch's latest build of this draft.
  useEffect(() => {
    let live = true;
    acted.current = false;
    adminApi.get<DraftBuildView>(`${url}?since=0`).then((v) => { if (live && !acted.current) show(v); }, (e: unknown) => { if (live && !acted.current) setErr(message(e)); });
    return () => { live = false; };
  }, [url]);

  // While it runs, append its log every second until it ends.
  const running = b?.state === "running";
  useEffect(() => {
    if (!running) return;
    let live = true;
    const t = setInterval(() => {
      const since = end.current;
      adminApi.get<DraftBuildView>(`${url}?since=${since}`).then((v) => {
        if (!live || end.current !== since) return;
        if (v.id !== b?.id) {
          // Another build started (another tab): read it from its start.
          end.current = 0;
          setLog("");
          setB({ ...v, state: "running" });
          return;
        }
        setB(v);
        setLog((l) => l + (v.log_skipped ? "…\n" : "") + v.log);
        end.current = v.log_end;
      }, (e: unknown) => { if (live) setErr(message(e)); });
    }, POLL_BUILD_MS);
    return () => { live = false; clearInterval(t); };
  }, [url, running, b?.id]);

  const act = async (fn: () => Promise<DraftBuildView>) => {
    setBusy(true);
    try {
      const v = await fn();
      acted.current = true;
      setErr("");
      show(v);
    } catch (e: unknown) {
      if (!(e instanceof Cancelled)) setErr(message(e));
    } finally {
      setBusy(false);
    }
  };
  const build = () => act(async () => {
    await guard();
    return adminApi.post<DraftBuildView>(url, { etag: d.etag });
  });
  const cancel = () => act(() => adminApi.post<DraftBuildView>(`${url}/cancel`, {}));

  const blocked = d.problems.length > 0;
  // The build is of the draft as it is now when it built this tree (the
  // draft's ETag is its quoted tree hash); this follows saves made since
  // the card read it.
  const current = b?.tree ? `"${b.tree}"` === d.etag : b?.current;
  const shown = b && b.state !== "unknown";
  return (
    <Section title="Build" sub="a test build of the draft as saved: it commits nothing">
      <Stack gap="xs">
        {err && <Alert color="red" withCloseButton onClose={() => setErr("")}>{err}</Alert>}
        {shown && (
          <>
            {b.state === "running" && <Text size="sm">running…</Text>}
            {b.state === "succeeded" && <Text size="sm">succeeded: <Code>{b.tag}</Code> <Code>{b.digest}</Code></Text>}
            {b.state === "failed" && <Text size="sm" c="red">failed: {b.error}</Text>}
            {!current && <Text size="sm" c="dimmed">The draft changed since this build.</Text>}
            {log && <BuildLog log={log} />}
          </>
        )}
        <Group>
          <Button size="sm" variant="light" loading={busy && !running} disabled={busy || blocked || running}
            title={blocked ? "Fix the problems first" : running ? "A build is running" : undefined} onClick={() => void build()}>Build</Button>
          {running && <Button size="sm" variant="light" color="red" disabled={busy} onClick={() => void cancel()}>Cancel</Button>}
        </Group>
      </Stack>
    </Section>
  );
}

// BuildLog is the build's log, kept scrolled to its end as it grows.
function BuildLog({ log }: { log: string }) {
  const viewport = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const v = viewport.current;
    if (v) v.scrollTop = v.scrollHeight;
  }, [log]);
  return (
    <ScrollArea.Autosize mah={320} viewportRef={viewport}>
      <Code block aria-label="Build log">{log}</Code>
    </ScrollArea.Autosize>
  );
}

const message = (e: unknown) => e instanceof Error ? e.message : String(e);
