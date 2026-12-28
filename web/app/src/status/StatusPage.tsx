import { Loader } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { Link, useLocation, useSearchParams } from "react-router";
import { apiGet, POLL_MS, type ApiError } from "../api/client";
import type { StatusDistrict, StatusTicket, StatusView } from "../api/types";
import { cleanPoint, pointLabel, type Point } from "../books/point";
import { Problem } from "../Problem";
import { booksPath } from "../paths";
import { NotFound } from "../routes/NotFound";
import { useRail } from "../rail/useRail";
import { AgentChats, editorOf, standingAgents } from "./AgentChats";
import { BoardView } from "./BoardView";
import { DrillWindow } from "./DrillWindow";
import type { Marker } from "./map";
import { layoutDistricts, UNPLACED } from "./iso";
import { ModelMap } from "./model/ModelMap";
import { StatusLists } from "./StatusLists";
import { MORNING, STATUS, statusOf, type Pointer, type Status } from "./statuses";
import { BlockerCard, TicketCard } from "./TicketCard";
import "../panes/look.css";
import "./status.css";

// statusQueryKey is a project's status view's query key; a `changed` event
// refetches it.
export const statusQueryKey = (project: string) => ["status", project];

export const useStatus = (project: string) => useQuery<StatusView, ApiError>({
  queryKey: statusQueryKey(project),
  queryFn: () => apiGet<StatusView>(`projects/${encodeURIComponent(project)}/status`),
  refetchInterval: POLL_MS,
});

// StatusPage is a project's status view (metafore/books/architecture/usage/jam/status-view.md):
// the top bar with a meter per status and Books, the status lists on the
// left, the map with a marker per ticket in the middle, and the standing
// agents' chats on the right. Clicking a district or a marker opens its
// window and points the chats at it. The Map | Board switch shows the map or
// the project's Books view, where what the viewer points at points the chats.
// Each keeps its own target, and once shown stays mounted while hidden, so the
// map keeps its zoom and windows and the Books view its page and scroll.
export function StatusPage({ project }: { project: string }) {
  const q = useStatus(project);
  const here = useLocation();
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here.pathname + here.search} />;
  // A failed refresh keeps the last answer on screen, and says so.
  return <View v={q.data} stale={q.isError ? q.error : null} />;
}

// Open is the card on screen, by identifier: it shows the live ticket.
type Open = { kind: "ticket" | "blocker"; id: string } | null;
// Target is what the viewer last clicked on the map, by identifier: the chats
// point at its live ticket or district.
type Target = { kind: "ticket" | "blocker" | "district"; id: string } | null;

function View({ v, stale }: { v: StatusView; stale: ApiError | null }) {
  const rail = useRail();
  const agents = standingAgents(rail.data, v.agents);
  const [hidden, setHidden] = useState<Set<Status>>(new Set());
  // ?district= opens a district's window, and ?ticket= a ticket's card (the
  // Books view's page panel links so).
  const [search] = useSearchParams();
  const [drillId, setDrillId] = useState(() => search.get("district") ?? "");
  const [card, setCard] = useState<Open>(() => (search.get("ticket") ? { kind: "ticket", id: search.get("ticket")! } : null));
  const [hover, setHover] = useState("");
  const [target, setTarget] = useState<Target>(() => {
    const ticket = search.get("ticket");
    const district = search.get("district");
    return ticket ? { kind: "ticket", id: ticket } : district ? { kind: "district", id: district } : null;
  });
  const [tab, setTab] = useState("");
  const [draft, setDraft] = useState("");
  const [onBoard, setOnBoard] = useState(false);
  const [boardSeen, setBoardSeen] = useState(false);
  // boardPoint is what the viewer last pointed at in the Books view.
  const [boardPoint, setBoardPoint] = useState<Point | null>(null);
  const pointBoard = (p: Point) => setBoardPoint(cleanPoint(p));
  // A link from the Books view to the status page opens the map at its
  // district's window, or its ticket's card, as ?district= and ?ticket= do.
  const fromBooks = (q: URLSearchParams) => {
    const ticket = q.get("ticket");
    const district = q.get("district");
    if (!ticket && !district) return;
    setOnBoard(false);
    if (district) setDrillId(district);
    if (ticket) setCard({ kind: "ticket", id: ticket });
    setTarget(ticket ? { kind: "ticket", id: ticket } : { kind: "district", id: district! });
  };
  const show = (board: boolean) => {
    setOnBoard(board);
    if (board) setBoardSeen(true);
  };
  const districts = useMemo(() => layoutDistricts(v.map?.districts ?? []), [v.map]);
  // A ticket on a district the map doesn't have stands on the lot.
  const tickets = useMemo(() => {
    const ids = new Set(districts.map((d) => d.id));
    return v.tickets.map((t) => (ids.has(t.district) ? t : { ...t, district: UNPLACED }));
  }, [districts, v.tickets]);
  const nameOf = (id: string) => districts.find((d) => d.id === id)?.name ?? districts.find((d) => d.id === UNPLACED)!.name;

  const toggle = (s: Status) => setHidden((h) => {
    const n = new Set(h);
    if (!n.delete(s)) n.add(s);
    return n;
  });
  const openTicket = (t: StatusTicket) => {
    setCard({ kind: "ticket", id: t.identifier });
    setTarget({ kind: "ticket", id: t.identifier });
  };
  const openMarker = (m: Marker) => {
    if (m.kind === "ticket") openTicket(m.t);
    else {
      setCard({ kind: "blocker", id: m.b.identifier });
      setTarget({ kind: "blocker", id: m.b.identifier });
    }
  };
  const openDistrict = (d: StatusDistrict) => {
    setDrillId(d.id);
    setTarget({ kind: "district", id: d.id });
  };
  const ground = () => {
    setDrillId("");
    setTarget(null);
  };
  // Ask the editor is offered only when an agent's name says it is one.
  const editor = editorOf(agents);
  const ask = (t: StatusTicket) => {
    if (!editor) return;
    setTab(editor.session);
    setDraft(`What's the state of ${t.identifier}?`);
  };
  const openT = card?.kind === "ticket" ? tickets.find((t) => t.identifier === card.id) : undefined;
  const openB = card?.kind === "blocker" ? v.outside.find((b) => b.identifier === card.id) : undefined;
  // The window shows the live district, by identifier, as the card does.
  const drill = drillId ? districts.find((d) => d.id === drillId) : undefined;
  const mapPointing = useMemo((): Pointer | null => {
    if (target?.kind === "ticket") {
      const t = tickets.find((t) => t.identifier === target.id);
      return t ? { label: t.identifier, url: t.url } : null;
    }
    if (target?.kind === "blocker") {
      const b = v.outside.find((b) => b.identifier === target.id);
      return b ? { label: b.identifier, url: b.url } : null;
    }
    if (target?.kind === "district") {
      const d = districts.find((d) => d.id === target.id);
      return d ? { label: `the ${d.name} district`, url: "" } : null;
    }
    return null;
  }, [target, tickets, v.outside, districts]);
  // A refresh that drops what is open, or pointed at, closes it and stops the
  // chats pointing at it for good: a later answer that has it again doesn't
  // bring it back.
  if (card && !openT && !openB) setCard(null);
  if (drillId && !drill) setDrillId("");
  if (target && !mapPointing) setTarget(null);
  // The chats point at the target of the view on screen.
  const pointing = onBoard ? (boardPoint && { label: pointLabel(boardPoint), url: "" }) : mapPointing;

  return (
    <div className="status-view jam-look">
      <header className="topbar" aria-label="Status">
        <div className="title"><b>{v.map?.title || v.project}</b><small>status · {v.project}</small></div>
        <div className="switch" role="group" aria-label="View">
          <button type="button" className={onBoard ? "" : "on"} aria-pressed={!onBoard} onClick={() => show(false)}>Map</button>
          <button type="button" className={onBoard ? "on" : ""} aria-pressed={onBoard} onClick={() => show(true)}>Board</button>
        </div>
        <div className="sp" />
        <div className="meters">
          {MORNING.map((s) => (
            <button key={s} type="button" className={hidden.has(s) ? "meter off" : "meter"} aria-pressed={!hidden.has(s)} onClick={() => toggle(s)}
              title={hidden.has(s) ? "Show these markers" : "Hide these markers"}>
              <span className="dot" style={{ background: STATUS[s].color }} />{STATUS[s].meter} <b>{tickets.filter((t) => statusOf(t) === s).length}</b>
            </button>
          ))}
        </div>
        <div className="sp" />
        <Link className="btn" to={booksPath(v.project)}>Books</Link>
      </header>
      <div className={onBoard ? "main on-board" : "main"}>
        <StatusLists tickets={tickets} onTicket={openTicket} onHover={setHover} hidden={onBoard} />
        <div className="stage">
          <div className="notes">
            {stale && <div className="note err" role="alert">Couldn't refresh: {stale.message} — the view shows the last answer.</div>}
            {!onBoard && v.mapMissing && <div className="note" role="note">This project has no map yet: every ticket is on the Not on any page lot.</div>}
          </div>
          {boardSeen && (
            <div className="layer" hidden={!onBoard}>
              <BoardView project={v.project} onPoint={pointBoard} onStatus={fromBooks} />
            </div>
          )}
          <div className="layer" hidden={onBoard}>
            <ModelMap title={v.map?.title || v.project} districts={districts} links={v.map?.links ?? []} tickets={tickets} outside={v.outside}
              hidden={hidden} selected={drill?.id ?? ""} highlight={hover} onDistrict={openDistrict} onMarker={openMarker} onGround={ground} />
            <div className="hint">Click a district to drill in · click a marker for its ticket · drag windows by their title bar · scroll to zoom</div>
          </div>
        </div>
        <AgentChats agents={agents} tab={tab} onTab={setTab} draft={draft} onDraft={setDraft} pointing={pointing} on={onBoard ? "board" : "map"} />
      </div>
      <div hidden={onBoard}>
        {drill && <DrillWindow key={drill.id} d={drill} tickets={tickets} onTicket={openTicket} onClose={ground} />}
        {openT && (
          <TicketCard key={openT.identifier} t={openT} district={nameOf(openT.district)} onAsk={editor ? ask : undefined} onClose={() => setCard(null)} />
        )}
        {openB && (
          <BlockerCard key={openB.identifier} b={openB} district={nameOf(openB.district)}
            blocks={tickets.filter((t) => t.blockers.some((b) => b.identifier === openB.identifier))} onTicket={openTicket} onClose={() => setCard(null)} />
        )}
      </div>
    </div>
  );
}
