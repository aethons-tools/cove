import { useQuery } from "@tanstack/react-query";
import { createContext, useContext, useMemo, type ReactNode } from "react";
import { apiGet, type ApiError } from "../api/client";
import type { WorkUnit } from "../api/types";
import { useTreeRequest } from "../books/tree/api";
import { useTreeEdit, type TreeEditing } from "../books/tree/useTreeEdit";

// OPEN_SPEC are a spec's states while the books pane draws its version.
export const OPEN_SPEC = new Set(["draft", "proposed", "approved", "building"]);

// A work tab's edit session of its unit's open spec (the architecture book's
// stage page, The spec part): the tab keeps it above its inner dock, and
// its books and spec parts both edit through it, so Edit in spec makes the
// page in books editable, and Save in spec saves it. spec is the open spec's
// id, which the session edits (none with no open spec).
export interface WorkEditValue { spec?: string; edit: TreeEditing }

const WorkEdit = createContext<WorkEditValue | null>(null);

// useWorkEdit is the tab's edit session; null outside a work tab.
export const useWorkEdit = () => useContext(WorkEdit);

// WorkEditProvider keeps the edit session of the open spec of the unit
// param names (the kind's wrap, kinds.tsx).
export function WorkEditProvider({ param, children }: { param: string; children: ReactNode }) {
  // The unit, as useWork (WorkItemPane) reads it, under the same query key:
  // keep the two alike. It isn't imported, so this stays out of the work
  // item pane's chunk; useWork's poll refreshes both.
  const u = useQuery<WorkUnit, ApiError>({ queryKey: ["work", param], queryFn: () => apiGet<WorkUnit>(`work/${encodeURIComponent(param)}`) }).data;
  const project = u?.project ?? "";
  const spec = u?.spec && OPEN_SPEC.has(u.spec.state) ? u.spec.id : undefined;
  const full = useTreeRequest(project, spec ?? "", !!spec);
  const edit = useTreeEdit(project, full.data?.id === spec ? full.data : undefined);
  const value = useMemo(() => ({ spec, edit }), [spec, edit]);
  return <WorkEdit.Provider value={value}>{children}</WorkEdit.Provider>;
}
