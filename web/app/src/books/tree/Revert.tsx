import { Button, Text } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { useState, type ReactNode } from "react";
import { editTreeRequest, useTreeRequest } from "./api";
import type { TreeChangeAt } from "./TreeDoc";

// Revert is a diff window's Revert on the read-only page (books-view.md,
// "Drawing a page"): it takes the change out of the request that made it at
// once, {op: drop, node}, and closes the window. It shows only to a member
// who may edit that request. A block several requests change gets one per
// request, named by its id.
export function Revert({ project, at }: { project: string; at: TreeChangeAt }): ReactNode {
  const req = at.req ?? "";
  const q = useTreeRequest(project, req, req !== "");
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const [failed, setFailed] = useState<string>();
  const r = q.data;
  if (!r || !r.moves.includes("edit") || at.node === "") return null;
  const revert = async () => {
    setBusy(true);
    setFailed(undefined);
    try {
      const next = await editTreeRequest(project, r.id, { version: r.version, ops: [{ op: "drop", node: at.node }] });
      qc.setQueryData(["books", project, "request", next.id], next);
      void qc.invalidateQueries({ queryKey: ["books", project] });
      at.close();
    } catch (e) {
      setFailed(e instanceof Error ? e.message : String(e));
      setBusy(false);
    }
  };
  return (
    <>
      {failed && <Text size="xs" c="red" role="alert">{failed}</Text>}
      <Button size="compact-xs" variant="default" loading={busy} onClick={() => void revert()}>{at.several ? `Revert ${r.id}` : "Revert"}</Button>
    </>
  );
}
