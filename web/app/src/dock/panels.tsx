import type { ComponentType } from "react";
import { ConversationPanel, RailPanel, SessionInfoPanel } from "../rail/dock";
import { ArtifactsPanel, PreviewsPanel, SessionPanel, StatusPanel, ThinkingPanel } from "../session/dock";
import { ItemPanel, WorkBooksPanel, WorkItemPanel, WorkLogPanel, WorkTreePanel } from "../work/dock";
import { BooksPanel, PageDetailsPanel } from "../books/dock";
import { AgentChatsPanel, DistrictPanel, MapPanel, StatusListsPanel, TicketPanel } from "../status/dock";

// The dock's panel kinds (the architecture book's member-tabs.md, Panels):
// each names its component, its title, where it opens, and the member tab
// that holds it. A kind with a param has one panel per thing, with the id
// <kind>:<param>; a kind without has one panel, whose id is the kind.

export const KINDS = [
  "rail", "conversation", "session", "session-info",
  "thinking", "previews", "artifacts", "status",
  "work-tree", "work-item", "work-log", "work-books",
  "books", "page-details",
  "map", "status-lists", "agent-chats",
  "item", "district", "ticket",
] as const;
export type Kind = (typeof KINDS)[number];
export const isKind = (v: unknown): v is Kind => typeof v === "string" && (KINDS as readonly string[]).includes(v);

// Place is where open adds a kind's panel (member-tabs.md, Opening a panel):
// edge, a group at the dock's left edge; main, the main group; below, right
// and left, beside the leader's group; float, a floating group over the
// leader.
export type Place = "edge" | "main" | "below" | "right" | "left" | "float";

// Tab is the member tab that holds a kind (member-tabs.md, The address).
export type Tab = "map" | "books" | "work" | "comms";

// PanelProps are what a kind's component gets: its param, for a kind with
// one panel per thing.
export interface PanelProps { param?: string }

export interface KindDef {
  title: string;
  place: Place;
  tab: Tab;
  // param: the kind has one panel per thing (the id is <kind>:<param>).
  param?: boolean;
  // leaders are the kinds whose last active panel this one follows
  // (follow.ts); on, that a leader's route opens it.
  leaders?: Kind[];
  on?: boolean;
  component: ComponentType<PanelProps>;
}

const SESSION_LEADERS: Kind[] = ["session", "conversation"];

export const PANELS: Record<Kind, KindDef> = {
  rail: { title: "Rail", place: "edge", tab: "comms", component: RailPanel },
  conversation: { title: "Conversation", place: "main", tab: "comms", param: true, component: ConversationPanel },
  session: { title: "Session", place: "main", tab: "comms", param: true, component: SessionPanel },
  "session-info": { title: "Session info", place: "below", tab: "comms", leaders: ["conversation"], on: true, component: SessionInfoPanel },
  thinking: { title: "Thinking", place: "right", tab: "comms", leaders: SESSION_LEADERS, component: ThinkingPanel },
  previews: { title: "Previews", place: "right", tab: "comms", leaders: SESSION_LEADERS, component: PreviewsPanel },
  artifacts: { title: "Artifacts", place: "right", tab: "comms", leaders: SESSION_LEADERS, component: ArtifactsPanel },
  status: { title: "Status", place: "right", tab: "comms", leaders: SESSION_LEADERS, component: StatusPanel },
  "work-tree": { title: "Work", place: "edge", tab: "work", component: WorkTreePanel },
  "work-item": { title: "Work item", place: "main", tab: "work", component: WorkItemPanel },
  "work-log": { title: "Work log", place: "below", tab: "work", leaders: ["work-item"], on: true, component: WorkLogPanel },
  "work-books": { title: "Books", place: "right", tab: "work", leaders: ["work-item"], on: true, component: WorkBooksPanel },
  books: { title: "Books", place: "main", tab: "books", param: true, component: BooksPanel },
  "page-details": { title: "Page details", place: "below", tab: "books", leaders: ["books"], on: true, component: PageDetailsPanel },
  map: { title: "Map", place: "main", tab: "map", param: true, component: MapPanel },
  "status-lists": { title: "Status lists", place: "left", tab: "map", leaders: ["map"], on: true, component: StatusListsPanel },
  "agent-chats": { title: "Agent chats", place: "right", tab: "map", leaders: ["map"], on: true, component: AgentChatsPanel },
  item: { title: "Work item", place: "float", tab: "books", param: true, leaders: ["books"], component: ItemPanel },
  district: { title: "District", place: "float", tab: "map", param: true, leaders: ["map"], component: DistrictPanel },
  ticket: { title: "Ticket", place: "float", tab: "map", param: true, leaders: ["map"], component: TicketPanel },
};

// The session pane's four tabs share one group.
export const SESSION_TABS: Kind[] = ["thinking", "previews", "artifacts", "status"];

// panelId is the id of kind's panel for param.
export const panelId = (kind: Kind, param?: string) => (PANELS[kind].param && param ? `${kind}:${param}` : kind);

// parsePanelId is panelId's inverse; null for an id of no kind.
export function parsePanelId(id: string): { kind: Kind; param?: string } | null {
  const i = id.indexOf(":");
  const kind = i < 0 ? id : id.slice(0, i);
  if (!isKind(kind)) return null;
  if (!PANELS[kind].param) return i < 0 ? { kind } : null;
  return i < 0 || i === id.length - 1 ? null : { kind, param: id.slice(i + 1) };
}

// followers are the kinds that follow kind.
export const followers = (kind: Kind): Kind[] => KINDS.filter((k) => PANELS[k].leaders?.includes(kind));
