import { ActionIcon, Menu, Tooltip } from "@mantine/core";
import { useEffect, useMemo, useRef, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router";
import type { ApiError } from "../api/client";
import type { StatusView } from "../api/types";
import { useBoot } from "../BootContext";
import type { FloatProps, MenuProps, PartProps } from "../dock/kinds";
import { useStage } from "../dock/context";
import { statusPath } from "../paths";
import { inScope, statusProject } from "../scope/scope";
import { useScope } from "../scope/useScope";
import { DistrictBody } from "./DrillWindow";
import { storeOf } from "./mapState";
import { BlockerBody, TicketBody } from "./TicketCard";
import { Chats, Lists, Loaded, Stage, TopBar, useView, type View, type Windows } from "./view";
import "../panes/look.css";
import "./status.css";
import { DropdownIcon } from "../icons";

// A map tab's parts (the architecture book's stage page, Tab kinds;
// status-page.md, The page): the map with its top bar and Map | Board, the
// status lists on its left and the agent chats on its right, all of the
// tab's project; and the district window and ticket card, which float over
// the stage as district:<project>/<id> and ticket:<project>/<key>. A
// project's parts and windows share its MapStore (storeOf), so a row
// hovered in the lists lights its marker, and what the map points at points
// the chats.

// splitRef is a district's or a ticket's param, <project>/<id>.
export const splitRef = (param = ""): [string, string] => {
  const i = param.indexOf("/");
  return i <= 0 ? ["", ""] : [param.slice(0, i), param.slice(i + 1)];
};

// useStageView is useView over the project's store, whose windows float
// over the stage.
function useStageView(v: StatusView): View {
  const { float, api } = useStage();
  const project = v.project;
  const windows = useMemo<Windows>(() => ({
    card: (c) => float("ticket", `${project}/${c.id}`),
    district: (id) => float("district", `${project}/${id}`),
    closeDistricts: () => {
      for (const p of api?.panels ?? []) if (p.id.startsWith(`district:${project}/`)) p.api.close();
    },
  }), [float, api, project]);
  return useView(v, storeOf(project), windows);
}

// StatusRoot is a status part's root, with the status view's look.
const StatusRoot = ({ children }: { children: ReactNode }) => (
  <div className="status-view jam-look docked">{children}</div>
);

// MapPart is the map part: the tab's project's top bar and map, with Map |
// Board.
export function MapPart({ param }: PartProps) {
  return <StatusRoot><Loaded project={param}>{(v, stale) => <MapOf v={v} stale={stale} />}</Loaded></StatusRoot>;
}

function MapOf({ v, stale }: { v: StatusView; stale: ApiError | null }) {
  const x = useStageView(v);
  return (
    <>
      <TopBar x={x} />
      <div className="main"><Stage x={x} stale={stale} /></div>
    </>
  );
}

// StatusListsPart is the status-lists part: the tab's project's status
// lists.
export function StatusListsPart({ param }: PartProps) {
  return <StatusRoot><Loaded project={param}>{(v) => <ListsOf v={v} />}</Loaded></StatusRoot>;
}

function ListsOf({ v }: { v: StatusView }) {
  return <Lists x={useStageView(v)} />;
}

// AgentChatsPart is the agent-chats part: the tab's project's agent chats,
// pointing at what its map, or its Board, points at.
export function AgentChatsPart({ param }: PartProps) {
  return <StatusRoot><Loaded project={param}>{(v) => <ChatsOf v={v} />}</Loaded></StatusRoot>;
}

function ChatsOf({ v }: { v: StatusView }) {
  return <Chats x={useStageView(v)} />;
}

// useMapHome is the project the stage's map tab opens: the first of the
// member's projects in scope, else their first. Undefined until the scope
// has loaded, so the tab doesn't open one project and stay on it; when the
// scope fails, their first.
export function useMapHome(): string | undefined {
  const boot = useBoot();
  const { data: scope, isError } = useScope();
  if (!scope && !isError) return undefined;
  return statusProject(boot.projects, scope) || undefined;
}

// MapMenu is the map tab's project menu: with more than one of the member's
// projects in scope, it opens another in the same tab.
export function MapMenu({ param }: MenuProps) {
  const boot = useBoot();
  const { data: scope } = useScope();
  const { open } = useStage();
  const theirs = scope ? boot.projects.filter((p) => inScope(scope, p)) : [];
  if (theirs.length < 2) return null;
  return (
    <Menu position="bottom-start" withinPortal>
      <Menu.Target>
        <Tooltip label="Open another project">
          <ActionIcon variant="subtle" size="sm" aria-label="Open another project" onPointerDown={(e) => e.stopPropagation()}><DropdownIcon size={20} /></ActionIcon>
        </Tooltip>
      </Menu.Target>
      <Menu.Dropdown>
        {theirs.map((p) => (
          <Menu.Item key={p} aria-current={p === param ? "true" : undefined} onClick={() => open("map", p)}>{p}</Menu.Item>
        ))}
      </Menu.Dropdown>
    </Menu>
  );
}

// routeWithout is the location with kind's search parameter taken off, when
// it's the map's route of project with that parameter naming id; null
// otherwise.
export function routeWithout(kind: "district" | "ticket", project: string, id: string, { pathname, search }: { pathname: string; search: string }): string | null {
  const q = new URLSearchParams(search);
  const route = statusPath(project);
  if ((pathname !== route && pathname !== route.slice(0, -"/status".length)) || q.get(kind) !== id) return null;
  q.delete(kind);
  return pathname + (q.size ? `?${q}` : "");
}

// useClearOnClose takes kind's search parameter, naming id, off the map's
// route when the person closes the floating window of kind for project and
// id, and a district's outline off the map.
function useClearOnClose(kind: "district" | "ticket", project: string, id: string) {
  const { api } = useStage();
  const navigate = useNavigate();
  const here = useLocation();
  const at = useRef(here);
  useEffect(() => { at.current = here; }, [here]);
  useEffect(() => {
    if (!api || !project) return;
    const fid = `${kind}:${project}/${id}`;
    const sub = api.onDidRemovePanel((p) => {
      if (p.id !== fid) return;
      // A move removes a panel and adds it back: only one gone for good
      // counts.
      queueMicrotask(() => {
        if (api.getPanel(fid)) return;
        if (kind === "district") storeOf(project).set((x) => (x.drillId === id ? { drillId: "" } : {}));
        const to = routeWithout(kind, project, id, at.current);
        if (to !== null) void navigate(to, { replace: true });
      });
    });
    return () => sub.dispose();
  }, [api, kind, project, id, navigate]);
}

// FloatBody is a floating window's body, as a FloatWindow's.
const FloatBody = ({ children }: { children: ReactNode }) => <div className="win docked"><div className="body">{children}</div></div>;

// DistrictFloat is the district:<project>/<id> window. While it's open, the
// map outlines the district.
export function DistrictFloat({ param }: FloatProps) {
  const [project, id] = splitRef(param);
  useClearOnClose("district", project, id);
  return <StatusRoot><Loaded project={project}>{(v) => <DistrictOf v={v} id={id} />}</Loaded></StatusRoot>;
}

// TicketFloat is the ticket:<project>/<key> window: the ticket's card, or an
// outside blocker's.
export function TicketFloat({ param }: FloatProps) {
  const [project, id] = splitRef(param);
  useClearOnClose("ticket", project, id);
  return <StatusRoot><Loaded project={project}>{(v) => <TicketOf v={v} id={id} />}</Loaded></StatusRoot>;
}

function DistrictOf({ v, id }: { v: StatusView; id: string }) {
  return <DistrictView x={useStageView(v)} id={id} />;
}

function TicketOf({ v, id }: { v: StatusView; id: string }) {
  return <TicketView x={useStageView(v)} id={id} />;
}

// DistrictView is district id's window in view x. A window the route opens
// outlines its district, and points the chats at it when they point at
// nothing, as ?district= does on the page.
export function DistrictView({ x, id }: { x: View; id: string }) {
  const { set } = x;
  useEffect(() => set((s) => ({ drillId: id, ...(s.target ? {} : { target: { kind: "district", id } }) })), [set, id]);
  const d = x.districts.find((d) => d.id === id);
  if (!d) return <p className="dim pad">The map has no district {id}.</p>;
  return <FloatBody><DistrictBody d={d} tickets={x.tickets} onTicket={x.openTicket} /></FloatBody>;
}

// TicketView is ticket id's card in view x, or an outside blocker's. A card
// the route opens points the chats at its ticket when they point at nothing
// or a district, as ?ticket= does on the page.
export function TicketView({ x, id }: { x: View; id: string }) {
  const { v, set } = x;
  const t = x.tickets.find((t) => t.identifier === id);
  const b = t ? undefined : v.outside.find((b) => b.identifier === id);
  const kind = b ? "blocker" : "ticket";
  useEffect(() => set((s) => (s.target && s.target.kind !== "district" ? {} : { target: { kind, id } })), [set, kind, id]);
  if (t) return <FloatBody><TicketBody t={t} district={x.nameOf(t.district)} onAsk={x.ask} /></FloatBody>;
  if (b) {
    const blocks = x.tickets.filter((t) => t.blockers.some((bl) => bl.identifier === b.identifier));
    return <FloatBody><BlockerBody b={b} district={x.nameOf(b.district)} blocks={blocks} onTicket={x.openTicket} /></FloatBody>;
  }
  return <p className="dim pad">{id} is no longer on the board.</p>;
}
