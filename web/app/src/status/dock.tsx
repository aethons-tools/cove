import { useEffect, useMemo, useRef, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router";
import type { ApiError } from "../api/client";
import type { StatusView } from "../api/types";
import { useDock } from "../dock/Dock";
import { leaderOf } from "../dock/follow";
import { parsePanelId, type PanelProps } from "../dock/panels";
import { statusPath } from "../paths";
import { DistrictBody } from "./DrillWindow";
import { storeOf } from "./mapState";
import { BlockerBody, TicketBody } from "./TicketCard";
import { Chats, Lists, Loaded, Stage, TopBar, useView, type Windows } from "./view";
import "../panes/look.css";
import "./status.css";

// The status view's panels in the dock (the architecture book's
// member-tabs.md, Panels; status-page.md, The page): the map with its top
// bar, the status lists and the agent chats beside it, following the last
// active map, and a district's window and a ticket's card floating over it.
// A project's panels share its MapStore (storeOf), so a row hovered in the
// lists lights its marker, and what the map points at points the chats.

// split is a district's or a ticket's param, <project>/<id>.
const split = (param = ""): [string, string] => {
  const i = param.indexOf("/");
  return i <= 0 ? ["", ""] : [param.slice(0, i), param.slice(i + 1)];
};

// useDockView is useView over the project's store, whose windows open as
// the dock's floating panels.
function useDockView(v: StatusView) {
  const { open, api } = useDock();
  const project = v.project;
  const windows = useMemo<Windows>(() => ({
    card: (c) => open("ticket", `${project}/${c.id}`),
    district: (id) => open("district", `${project}/${id}`),
    closeDistricts: () => {
      for (const p of api?.panels ?? []) {
        const ref = parsePanelId(p.id);
        if (ref?.kind === "district" && split(ref.param)[0] === project) p.api.close();
      }
    },
  }), [open, api, project]);
  return useView(v, storeOf(project), windows);
}

// Panel is a status panel's root, with the status view's look.
const Panel = ({ className, children }: { className?: string; children: ReactNode }) => (
  <div className={`status-view jam-look docked${className ? ` ${className}` : ""}`}>{children}</div>
);

// MapPanel is the map:<project> panel: the top bar and the map, with Map |
// Board.
export function MapPanel({ param = "" }: PanelProps) {
  return <Panel><Loaded project={param}>{(v, stale) => <MapOf v={v} stale={stale} />}</Loaded></Panel>;
}

function MapOf({ v, stale }: { v: StatusView; stale: ApiError | null }) {
  const x = useDockView(v);
  return (
    <>
      <TopBar x={x} />
      <div className="main"><Stage x={x} stale={stale} /></div>
    </>
  );
}

// useLastMap is the project of the map panel that was active last, as the
// dock's follow state has it (the follow rule); in a restored layout where
// no map has been active yet, an open map's. Undefined while no map is open.
export function useLastMap(): string | undefined {
  const { api, follow } = useDock();
  const id = leaderOf(follow, "status-lists") ?? api?.panels.find((p) => parsePanelId(p.id)?.kind === "map")?.id;
  return id === undefined ? undefined : parsePanelId(id)?.param;
}

// Follower is a panel that follows the last active map: what to open while
// none is.
function Follower({ what, children }: { what: string; children: (v: StatusView) => ReactNode }) {
  const project = useLastMap();
  if (!project) return <Panel className="follower"><p className="dim pad">Open a project's map to see its {what}.</p></Panel>;
  return <Panel className="follower"><Loaded key={project} project={project}>{(v) => children(v)}</Loaded></Panel>;
}

// StatusListsPanel is the status-lists panel: the last active map's status
// lists.
export function StatusListsPanel() {
  return <Follower what="status lists">{(v) => <ListsOf v={v} />}</Follower>;
}

const ListsOf = ({ v }: { v: StatusView }) => <Lists x={useDockView(v)} />;

// AgentChatsPanel is the agent-chats panel: the last active map's agent
// chats, pointing at what the map, or its Board, points at.
export function AgentChatsPanel() {
  return <Follower what="agent chats">{(v) => <ChatsOf v={v} />}</Follower>;
}

const ChatsOf = ({ v }: { v: StatusView }) => <Chats x={useDockView(v)} />;

// useClearOnClose takes kind's search parameter, naming id, off the map's
// route when the person closes the panel of kind for project and id, as
// closing its window did.
function useClearOnClose(kind: "district" | "ticket", project: string, id: string) {
  const { api } = useDock();
  const navigate = useNavigate();
  const here = useLocation();
  const at = useRef(here);
  useEffect(() => { at.current = here; }, [here]);
  useEffect(() => {
    if (!api || !project) return;
    const pid = `${kind}:${project}/${id}`;
    const sub = api.onDidRemovePanel((p) => {
      if (p.id !== pid) return;
      // A move removes a panel and adds it back: only one gone for good
      // counts.
      queueMicrotask(() => {
        if (api.getPanel(pid)) return;
        if (kind === "district") storeOf(project).set((x) => (x.drillId === id ? { drillId: "" } : {}));
        const { pathname, search } = at.current;
        const q = new URLSearchParams(search);
        const route = statusPath(project);
        if ((pathname !== route && pathname !== route.slice(0, -"/status".length)) || q.get(kind) !== id) return;
        q.delete(kind);
        void navigate({ pathname, search: q.size ? `?${q}` : "" }, { replace: true });
      });
    });
    return () => sub.dispose();
  }, [api, kind, project, id, navigate]);
}

// Window is a floating panel's body, as a FloatWindow's.
const Window = ({ children }: { children: ReactNode }) => <div className="win docked"><div className="body">{children}</div></div>;

// DistrictPanel is the district:<project>/<id> panel: the district's
// window. While it's open, the map outlines the district.
export function DistrictPanel({ param }: PanelProps) {
  const [project, id] = split(param);
  useClearOnClose("district", project, id);
  return <Panel><Loaded project={project}>{(v) => <DistrictOf v={v} id={id} />}</Loaded></Panel>;
}

function DistrictOf({ v, id }: { v: StatusView; id: string }) {
  const x = useDockView(v);
  const { set } = x;
  // A panel the route opens outlines its district, and points the chats at
  // it when they point at nothing, as ?district= does on the page.
  useEffect(() => set((s) => ({ drillId: id, ...(s.target ? {} : { target: { kind: "district", id } }) })), [set, id]);
  const d = x.districts.find((d) => d.id === id);
  if (!d) return <p className="dim pad">The map has no district {id}.</p>;
  return <Window><DistrictBody d={d} tickets={x.tickets} onTicket={x.openTicket} /></Window>;
}

// TicketPanel is the ticket:<project>/<key> panel: the ticket's card, or an
// outside blocker's.
export function TicketPanel({ param }: PanelProps) {
  const [project, id] = split(param);
  useClearOnClose("ticket", project, id);
  return <Panel><Loaded project={project}>{(v) => <TicketOf v={v} id={id} />}</Loaded></Panel>;
}

function TicketOf({ v, id }: { v: StatusView; id: string }) {
  const x = useDockView(v);
  const { set } = x;
  const t = x.tickets.find((t) => t.identifier === id);
  const b = t ? undefined : v.outside.find((b) => b.identifier === id);
  const kind = b ? "blocker" : "ticket";
  // A panel the route opens points the chats at its ticket when they point
  // at nothing or a district, as ?ticket= does on the page.
  useEffect(() => set((s) => (s.target && s.target.kind !== "district" ? {} : { target: { kind, id } })), [set, kind, id]);
  if (t) return <Window><TicketBody t={t} district={x.nameOf(t.district)} onAsk={x.ask} /></Window>;
  if (b) {
    const blocks = x.tickets.filter((t) => t.blockers.some((bl) => bl.identifier === b.identifier));
    return <Window><BlockerBody b={b} district={x.nameOf(b.district)} blocks={blocks} onTicket={x.openTicket} /></Window>;
  }
  return <p className="dim pad">{id} is no longer on the board.</p>;
}
