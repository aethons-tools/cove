import { Loader } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { useMemo, useState } from "react";
import { useLocation } from "react-router";
import { apiGet, POLL_MS, type ApiError } from "../api/client";
import type { StatusBlocker, StatusDistrict, StatusTicket, StatusView } from "../api/types";
import { Problem } from "../Problem";
import { NotFound } from "../routes/NotFound";
import { useRail } from "../rail/useRail";
import { AgentChats, editorOf, standingAgents } from "./AgentChats";
import { DrillWindow } from "./DrillWindow";
import { IsoMap, type Marker } from "./IsoMap";
import { layoutDistricts, UNPLACED } from "./iso";
import { StatusLists } from "./StatusLists";
import { MORNING, STATUS, statusOf, type Pointer, type Status } from "./statuses";
import { BlockerCard, TicketCard } from "./TicketCard";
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
// window and points the chats at it.
export function StatusPage({ project }: { project: string }) {
  const q = useStatus(project);
  const here = useLocation();
  if (q.isPending) return <Loader m="md" size="sm" />;
  if (!q.data) return q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here.pathname + here.search} />;
  return <View v={q.data} />;
}

type Open = { kind: "ticket"; t: StatusTicket } | { kind: "blocker"; b: StatusBlocker } | null;

function View({ v }: { v: StatusView }) {
  const rail = useRail();
  const agents = standingAgents(rail.data);
  const [hidden, setHidden] = useState<Set<Status>>(new Set());
  const [drill, setDrill] = useState<StatusDistrict | null>(null);
  const [card, setCard] = useState<Open>(null);
  const [hover, setHover] = useState("");
  const [pointing, setPointing] = useState<Pointer | null>(null);
  const [tab, setTab] = useState("");
  const [draft, setDraft] = useState("");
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
    setCard({ kind: "ticket", t });
    setPointing({ label: t.identifier, url: t.url });
  };
  const openMarker = (m: Marker) => {
    if (m.kind === "ticket") openTicket(m.t);
    else {
      setCard({ kind: "blocker", b: m.b });
      setPointing({ label: m.b.identifier, url: m.b.url });
    }
  };
  const openDistrict = (d: StatusDistrict) => {
    setDrill(d);
    setPointing({ label: `the ${d.name} district`, url: "" });
  };
  const ground = () => {
    setDrill(null);
    setPointing(null);
  };
  const ask = (t: StatusTicket) => {
    const ed = editorOf(agents);
    if (ed) setTab(ed.session);
    setDraft(`What's the state of ${t.identifier}?`);
  };

  return (
    <div className="status-view">
      <header className="top" aria-label="Status">
        <div className="title"><b>{v.map?.title || v.project}</b><small>status · {v.project}</small></div>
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
        {v.docsSite && <a className="btn" href={v.docsSite} target="_blank" rel="noreferrer">Books</a>}
      </header>
      <div className="main">
        <StatusLists tickets={tickets} onTicket={openTicket} onHover={setHover} />
        <div className="stage">
          {v.mapMissing && <div className="note" role="note">This project has no map yet: every ticket is on the Not on any page lot.</div>}
          <IsoMap title={v.map?.title || v.project} districts={districts} links={v.map?.links ?? []} tickets={tickets} outside={v.outside}
            hidden={hidden} selected={drill?.id ?? ""} highlight={hover} onDistrict={openDistrict} onMarker={openMarker} onGround={ground} />
          <div className="hint">Click a district to drill in · click a marker for its ticket · drag windows by their title bar · scroll to zoom</div>
        </div>
        <AgentChats agents={agents} tab={tab} onTab={setTab} draft={draft} onDraft={setDraft} pointing={pointing} />
      </div>
      {drill && <DrillWindow key={drill.id} d={drill} tickets={tickets} onTicket={openTicket} onClose={ground} />}
      {card?.kind === "ticket" && (
        <TicketCard key={card.t.identifier} t={card.t} district={nameOf(card.t.district)} onAsk={ask} onClose={() => setCard(null)} />
      )}
      {card?.kind === "blocker" && (
        <BlockerCard key={card.b.identifier} b={card.b} district={nameOf(card.b.district)}
          blocks={tickets.filter((t) => t.blockers.some((b) => b.identifier === card.b.identifier))} onTicket={openTicket} onClose={() => setCard(null)} />
      )}
    </div>
  );
}
