import { Loader } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { useEffect, useMemo, useState, type ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { apiGet, POLL_MS, type ApiError } from "../api/client";
import type { StatusDistrict, StatusTicket, StatusView } from "../api/types";
import { cleanPoint, pointLabel, type Point } from "../books/point";
import { Problem } from "../Problem";
import { booksPath } from "../paths";
import { NotFound } from "../routes/NotFound";
import { useRail } from "../rail/useRail";
import { AgentChats, editorOf, standingAgents } from "./AgentChats";
import { BoardView } from "./BoardView";
import { layoutDistricts, UNPLACED } from "./iso";
import { MapEditor } from "./MapEditor";
import type { Marker } from "./map";
import { useMapState, type MapStore, type Open } from "./mapState";
import { ModelMap } from "./model/ModelMap";
import { StatusLists } from "./StatusLists";
import { MORNING, STATUS, statusOf, type Pointer, type Status } from "./statuses";

// The parts of the status view that the narrow page (StatusPage.tsx) and the
// stage's map tab (parts.tsx) share: the status API's query, the view's model,
// its actions over a MapStore, and the top bar, the stage, the lists and the
// chats drawn from them.

// statusQueryKey is a project's status view's query key; a `changed` event
// refetches it.
export const statusQueryKey = (project: string) => ["status", project];

export const useStatus = (project: string) => useQuery<StatusView, ApiError>({
  queryKey: statusQueryKey(project),
  queryFn: () => apiGet<StatusView>(`projects/${encodeURIComponent(project)}/status`),
  refetchInterval: POLL_MS,
});

// Loaded draws children with the project's status view once it has one: a
// loader before, the API's error in its place when it fails, and the last
// answer with the error (stale) when a refresh fails.
export function Loaded({ project, children }: { project: string; children: (v: StatusView, stale: ApiError | null) => ReactNode }) {
  const q = useStatus(project);
  const here = useLocation();
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here.pathname + here.search} />;
  return children(q.data, q.isError ? q.error : null);
}

// Windows open the view's windows: on the narrow page, in its store; in the
// dock, as floating panels.
export interface Windows {
  card(c: NonNullable<Open>): void;
  district(id: string): void;
  // closeDistricts closes the district windows (clicking the ground).
  closeDistricts(): void;
}

export type View = ReturnType<typeof useView>;

// useView is the status view v as its parts draw it, over store: the
// districts laid out, the tickets on them, the standing agents, what the
// chats point at, and what clicking does.
export function useView(v: StatusView, store: MapStore, windows: Windows) {
  const s = useMapState(store);
  const set = store.set;
  const rail = useRail();
  const agents = standingAgents(rail.data, v.agents);
  const districts = useMemo(() => layoutDistricts(v.map?.districts ?? []), [v.map]);
  // A ticket on a district the map doesn't have stands on the lot.
  const tickets = useMemo(() => {
    const ids = new Set(districts.map((d) => d.id));
    return v.tickets.map((t) => (ids.has(t.district) ? t : { ...t, district: UNPLACED }));
  }, [districts, v.tickets]);
  const nameOf = (id: string) => districts.find((d) => d.id === id)?.name ?? districts.find((d) => d.id === UNPLACED)!.name;
  // Ask the editor is offered only when an agent's name says it is one.
  const editor = editorOf(agents);

  const openTicket = (t: StatusTicket) => {
    windows.card({ kind: "ticket", id: t.identifier });
    set({ target: { kind: "ticket", id: t.identifier } });
  };
  const openMarker = (m: Marker) => {
    if (m.kind === "ticket") return openTicket(m.t);
    windows.card({ kind: "blocker", id: m.b.identifier });
    set({ target: { kind: "blocker", id: m.b.identifier } });
  };
  const openDistrict = (d: StatusDistrict) => {
    windows.district(d.id);
    set({ drillId: d.id, target: { kind: "district", id: d.id } });
  };
  const ground = () => {
    windows.closeDistricts();
    set({ drillId: "", target: null });
  };
  const ask = editor ? (t: StatusTicket) => set({ tab: editor.session, draft: `What's the state of ${t.identifier}?` }) : undefined;
  const toggle = (st: Status) => set((x) => {
    const n = new Set(x.hidden);
    if (!n.delete(st)) n.add(st);
    return { hidden: n };
  });
  const show = (board: boolean) => set(board ? { onBoard: true, boardSeen: true } : { onBoard: false });
  const pointBoard = (p: Point) => set({ boardPoint: cleanPoint(p) });
  // A link from the Books view to the status page opens the map at its
  // district's window, or its ticket's card, as ?district= and ?ticket= do.
  const fromBooks = (q: URLSearchParams) => {
    const ticket = q.get("ticket");
    const district = q.get("district");
    if (!ticket && !district) return;
    set({ onBoard: false });
    if (district) {
      windows.district(district);
      set({ drillId: district });
    }
    if (ticket) windows.card({ kind: "ticket", id: ticket });
    set({ target: ticket ? { kind: "ticket", id: ticket } : { kind: "district", id: district! } });
  };

  const mapPointing = useMemo((): Pointer | null => {
    const t = s.target;
    if (t?.kind === "ticket") {
      const x = tickets.find((x) => x.identifier === t.id);
      return x ? { label: x.identifier, url: x.url } : null;
    }
    if (t?.kind === "blocker") {
      const b = v.outside.find((b) => b.identifier === t.id);
      return b ? { label: b.identifier, url: b.url } : null;
    }
    if (t?.kind === "district") {
      const d = districts.find((d) => d.id === t.id);
      return d ? { label: `the ${d.name} district`, url: "" } : null;
    }
    return null;
  }, [s.target, tickets, v.outside, districts]);
  // A refresh that drops what is pointed at, or the district outlined, stops
  // the chats pointing at it for good: a later answer that has it again
  // doesn't bring it back.
  const lost = (s.target && !mapPointing) || (s.drillId && !districts.some((d) => d.id === s.drillId));
  useEffect(() => {
    if (!lost) return;
    set((x) => ({
      ...(x.target && !mapPointing ? { target: null } : {}),
      ...(x.drillId && !districts.some((d) => d.id === x.drillId) ? { drillId: "" } : {}),
    }));
  }, [lost, mapPointing, districts, set]);
  // The chats point at the target of the view on screen.
  const pointing = s.onBoard ? (s.boardPoint && { label: pointLabel(s.boardPoint), url: "" }) : mapPointing;

  return {
    v, s, set, agents, editor, districts, tickets, nameOf, pointing,
    openTicket, openMarker, openDistrict, ground, ask, toggle, show, pointBoard, fromBooks,
  };
}

// TopBar is the view's top bar: the map's title, the Map | Board switch, a
// meter per status, Books, and, for the project's approvers, Edit map (Create
// map when it has none), which opens the map editor over the map.
export function TopBar({ x }: { x: View }) {
  const { v, s, tickets } = x;
  const [editing, setEditing] = useState(false);
  return (
    <>
    <header className="topbar" aria-label="Status">
      <div className="title"><b>{v.map?.title || v.project}</b><small>status · {v.project}</small></div>
      <div className="switch" role="group" aria-label="View">
        <button type="button" className={s.onBoard ? "" : "on"} aria-pressed={!s.onBoard} onClick={() => x.show(false)}>Map</button>
        <button type="button" className={s.onBoard ? "on" : ""} aria-pressed={s.onBoard} onClick={() => x.show(true)}>Board</button>
      </div>
      <div className="sp" />
      <div className="meters">
        {MORNING.map((st) => (
          <button key={st} type="button" className={s.hidden.has(st) ? "meter off" : "meter"} aria-pressed={!s.hidden.has(st)} onClick={() => x.toggle(st)}
            title={s.hidden.has(st) ? "Show these markers" : "Hide these markers"}>
            <span className="dot" style={{ background: STATUS[st].color }} />{STATUS[st].meter} <b>{tickets.filter((t) => statusOf(t) === st).length}</b>
          </button>
        ))}
      </div>
      <div className="sp" />
      {v.canEditMap && <button type="button" onClick={() => setEditing(true)}>{v.mapMissing ? "Create map" : "Edit map"}</button>}
      <Link className="btn" to={booksPath(v.project)}>Books</Link>
    </header>
    {editing && <MapEditor project={v.project} creating={v.mapMissing} onClose={() => setEditing(false)} />}
    </>
  );
}

// Stage is the view's middle: its notes, and the map or, once shown, the
// Books view, both kept mounted.
export function Stage({ x, stale }: { x: View; stale: ApiError | null }) {
  const { v, s, districts, tickets } = x;
  return (
    <div className="stage">
      <div className="notes">
        {stale && <div className="note err" role="alert">Couldn't refresh: {stale.message} — the view shows the last answer.</div>}
        {!s.onBoard && v.mapMissing && <div className="note" role="note">This project has no map yet: every ticket is on the Not on any page lot.</div>}
      </div>
      {s.boardSeen && (
        <div className="layer" hidden={!s.onBoard}>
          <BoardView project={v.project} onPoint={x.pointBoard} onStatus={x.fromBooks} />
        </div>
      )}
      <div className="layer" hidden={s.onBoard}>
        <ModelMap title={v.map?.title || v.project} districts={districts} links={v.map?.links ?? []} tickets={tickets} outside={v.outside}
          hidden={s.hidden} selected={s.drillId} highlight={s.hover} onDistrict={x.openDistrict} onMarker={x.openMarker} onGround={x.ground} />
        <div className="hint">Click a district to drill in · click a marker for its ticket · drag windows by their title bar · scroll to zoom</div>
      </div>
    </div>
  );
}

// Lists is the view's status lists; hidden keeps them mounted, folds and
// all, while the Board is on screen.
export const Lists = ({ x, hidden }: { x: View; hidden?: boolean }) => (
  <StatusLists tickets={x.tickets} onTicket={x.openTicket} onHover={(hover) => x.set({ hover })} hidden={hidden} />
);

// Chats is the view's agent chats, pointing at what's pointed at on screen.
export const Chats = ({ x }: { x: View }) => (
  <AgentChats agents={x.agents} tab={x.s.tab} onTab={(tab) => x.set({ tab })} draft={x.s.draft} onDraft={(draft) => x.set({ draft })}
    pointing={x.pointing} on={x.s.onBoard ? "board" : "map"} />
);
