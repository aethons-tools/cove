import { Loader } from "@mantine/core";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { API, apiAt, apiGet, ApiError, type Raw } from "../api/client";
import type { BookFinding, ProjectMap, ProjectMapRefusal, ProjectMapSaved } from "../api/types";
import { FloatWindow } from "../FloatWindow";
import { statusQueryKey } from "./view";

// The map editor (the architecture book's status page, "Editing the map"):
// an approver edits the project's map as YAML over the map, and saves it
// with the version the editor read.

const mapPath = (p: string) => `projects/${encodeURIComponent(p)}/map`;

// MapRefused is a refused save: for a 409 on the version, stale, with the
// map's version now when Jam knows it; for a 422, the map's bad-map
// findings.
export class MapRefused extends ApiError {
  constructor(e: ApiError, public stale = false, public version?: number, public findings: BookFinding[] = []) {
    super(e.status, e.code, e.message);
  }
}

// saveMap puts the map's YAML at version, answering its new version.
export async function saveMap(p: string, m: ProjectMap): Promise<ProjectMapSaved> {
  let raw: Raw | undefined;
  try {
    return await apiAt(API, undefined, (r) => { raw = r; }).put<ProjectMapSaved>(mapPath(p), m);
  } catch (e) {
    const r = raw?.json as ProjectMapRefusal | undefined;
    if (e instanceof ApiError && r) throw new MapRefused(e, r.stale ?? false, r.version, r.findings ?? []);
    throw e;
  }
}

// Problem is what the editor says above the text: a refusal's findings, a
// stale version (with Reload), or an error.
type Problem = { findings: BookFinding[] } | { stale: true } | { error: string };

// MapEditor is the editor's window. It reads the map when it opens and on
// Reload, each read starting the text afresh; Save keeps the text when Jam
// refuses it, and a save that stands closes the window. Cancel drops the
// text. creating titles it Create map, for a project with no map yet.
export function MapEditor({ project, creating = false, onClose }: { project: string; creating?: boolean; onClose: () => void }) {
  // Not under "books" or "status": a signal mustn't read the map under the
  // text being edited.
  const q = useQuery<ProjectMap, ApiError>({
    queryKey: ["map-editor", project],
    queryFn: () => apiGet<ProjectMap>(mapPath(project)),
    staleTime: Infinity, gcTime: 0, refetchOnWindowFocus: false,
  });
  const reload = () => void q.refetch();
  return (
    <FloatWindow title={creating ? "Create map" : "Edit map"} at={editorAt()} className="map-editor" onClose={onClose}>
      {q.data
        ? <Edit key={q.dataUpdatedAt} project={project} read={q.data} reloading={q.isFetching} onReload={reload} onClose={onClose} />
        : q.isError
          ? <div className="err" role="alert">{q.error.message} <button type="button" disabled={q.isFetching} onClick={reload}>Reload</button></div>
          : <Loader size="sm" />}
    </FloatWindow>
  );
}

// editorAt is where the editor opens: near the view's left edge, and on a
// narrow screen far enough left that its 560px window fits.
const editorAt = () => ({ x: Math.max(8, Math.min(80, window.innerWidth - 560 - 8)), y: 70 });

// Edit is the text of the map as read, and what Save says of it.
function Edit({ project, read, reloading, onReload, onClose }: {
  project: string; read: ProjectMap; reloading: boolean; onReload: () => void; onClose: () => void;
}) {
  const client = useQueryClient();
  const [text, setText] = useState(read.yaml);
  const [problem, setProblem] = useState<Problem | null>(null);
  const [busy, setBusy] = useState(false);

  const save = async () => {
    setBusy(true);
    try {
      await saveMap(project, { yaml: text, version: read.version });
      void client.invalidateQueries({ queryKey: statusQueryKey(project) });
      onClose();
    } catch (e) {
      if (e instanceof MapRefused && e.status === 422) setProblem({ findings: e.findings });
      else if (e instanceof MapRefused && e.status === 409 && e.stale) setProblem({ stale: true });
      else setProblem({ error: e instanceof Error ? e.message : String(e) });
      setBusy(false);
    }
  };

  return (
    <>
      {problem && "findings" in problem && (
        <div className="err" role="alert">
          Jam can't read this map:
          <ul>{problem.findings.map((f, i) => <li key={i}>{f.line > 0 ? `line ${f.line}: ` : ""}{f.message}</li>)}</ul>
        </div>
      )}
      {problem && "stale" in problem && (
        <div className="err" role="alert">
          Someone saved the map since you opened it. <button type="button" disabled={reloading} onClick={onReload}>Reload</button>
        </div>
      )}
      {problem && "error" in problem && <div className="err" role="alert">{problem.error}</div>}
      <textarea aria-label="Map YAML" spellCheck={false} value={text} onChange={(e) => setText(e.currentTarget.value)} />
      <div className="acts">
        <button type="button" disabled={busy || reloading} onClick={() => void save()}>Save</button>
        <button type="button" onClick={onClose}>Cancel</button>
      </div>
    </>
  );
}
