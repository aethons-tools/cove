import type { ComponentType, ReactNode } from "react";
import type { DockviewApi } from "dockview-react";
import { booksPath, conversationPath, sessionPath, statusPath, workPath } from "../paths";
import { ConversationPart, SessionStatusPart } from "../rail/parts";
import { ActivityPart, ArtifactsPart, PreviewsPart, ThinkingPart, TimelinePart } from "../session/parts";
import { BooksPart, ItemPart, LogPart, WorkDetailsPart, WorkSpecPart } from "../work/parts";
import { WorkEditProvider } from "../work/edit";
import { itemFloat } from "../work/float";
import { DetailsPart, PagePart, TocPart, useBookName } from "../books/parts";
import { useConversationHead } from "../conversation/useConversation";
import { useSessionHead } from "../session/useSession";
import { splitBook, type TabParams } from "./tab";
import { BookIcon, ConversationIcon, MapIcon, SessionIcon, WorkItemIcon, type IconProps } from "../icons";
import { AgentChatsPart, DistrictFloat, MapMenu, MapPart, StatusListsPart, TicketFloat } from "../status/parts";

// The stage's tab kinds (the architecture book's stage page, Tab kinds): each
// names its icon, its title, its route, its parts in their default
// arrangement, and its peek's parts. A tab's id is <kind>:<param>. Each
// area's parts come from its own folder's parts.tsx.

export const TAB_KINDS = ["map", "conversation", "session", "book", "work"] as const;
export type TabKind = (typeof TAB_KINDS)[number];
export const isTabKind = (v: unknown): v is TabKind => typeof v === "string" && (TAB_KINDS as readonly string[]).includes(v);

export const PARTS = [
  "map", "status-lists", "agent-chats",
  "conversation", "session-status", "activity", "thinking", "timeline", "previews", "artifacts",
  "toc", "page", "details",
  "item", "log", "books", "spec",
] as const;
export type Part = (typeof PARTS)[number];
export const isPart = (v: unknown): v is Part => typeof v === "string" && (PARTS as readonly string[]).includes(v);

// PartProps are what a part's component gets: its tab's kind and param,
// whether the tab is a peek, and the tab's inner dock, in which a part
// brings another forward (absent outside one). The tab's params are useTab's
// (tab.ts).
export interface PartProps { kind: TabKind; param: string; peek: boolean; dock?: DockviewApi }

// DetailsOf is the page details part: of a book tab's page, or of the page a
// work tab's books part shows.
function DetailsOf(props: PartProps) {
  return props.kind === "work" ? <WorkDetailsPart {...props} /> : <DetailsPart {...props} />;
}

export const PART_DEFS: Record<Part, { title: string; component: ComponentType<PartProps> }> = {
  map: { title: "Map", component: MapPart },
  "status-lists": { title: "Status lists", component: StatusListsPart },
  "agent-chats": { title: "Agent chats", component: AgentChatsPart },
  conversation: { title: "Conversation", component: ConversationPart },
  "session-status": { title: "Session status", component: SessionStatusPart },
  activity: { title: "Activity", component: ActivityPart },
  thinking: { title: "Thinking", component: ThinkingPart },
  timeline: { title: "Timeline", component: TimelinePart },
  previews: { title: "Previews", component: PreviewsPart },
  artifacts: { title: "Artifacts", component: ArtifactsPart },
  toc: { title: "Contents", component: TocPart },
  page: { title: "Page", component: PagePart },
  details: { title: "Details", component: DetailsOf },
  item: { title: "Item", component: ItemPart },
  log: { title: "Work log", component: LogPart },
  books: { title: "Books", component: BooksPart },
  spec: { title: "Spec", component: WorkSpecPart },
};

// Place is where a part goes in its kind's default arrangement: the first
// part fills the dock; each other goes beside (left, right, below) or with
// (within) the part named by of, or, when that one isn't laid out, the part
// named by or, else the first part laid out.
export interface Place { part: Part; of?: Part; or?: Part; direction?: "left" | "right" | "below" | "within"; size?: number }

// MenuProps are what a kind's tab menu gets: its tab's param.
export interface MenuProps { param: string }

export interface KindDef {
  icon: ComponentType<IconProps>;
  // menu, when the kind has one, is drawn on its tab's header, after the
  // title (a map tab's project menu).
  menu?: ComponentType<MenuProps>;
  // title is the tab's title until its thing's name is known; useName, when
  // the kind has one, is the name, once it is (a hook: the tab's header
  // calls it).
  title(param: string): string;
  useName?(param: string, params: TabParams): string | undefined;
  route(param: string): string;
  // arrangement is the kind's parts, in the default arrangement, in order.
  arrangement: Place[];
  // later is the parts the kind gained after its arrangement was first
  // saved: each part laid out carries them in its params (partParams), and
  // a saved arrangement whose parts don't name one predates it, and takes
  // it in its default place.
  later?: Part[];
  peek(): Part[];
  // wrap, when the kind has one, is drawn around its tab's (or peek's)
  // inner dock: what its parts share (a work tab's edit session).
  wrap?: ComponentType<{ param: string; children: ReactNode }>;
}

// A session's parts beside its conversation or activity: the session pane's
// four in one group on its right, and session-status under it. Timeline
// came later (SESSION_LATER).
const SESSION_PARTS: Place[] = [
  { part: "thinking", direction: "right", size: 360 },
  { part: "timeline", of: "thinking", or: "previews", direction: "within" },
  { part: "previews", of: "thinking", direction: "within" },
  { part: "artifacts", of: "thinking", direction: "within" },
  { part: "session-status", direction: "below", size: 200 },
];

const SESSION_LATER: Part[] = ["timeline"];

const partsOf = (places: Place[]) => places.map((p) => p.part);

// A conversation's name is its label; a session's, its label, else its
// short id.
const useConversationName = (param: string) => useConversationHead(param).data?.label || undefined;
const useSessionName = (param: string) => {
  const h = useSessionHead(param).data;
  return h?.label || h?.short_id || undefined;
};

export const KIND_DEFS: Record<TabKind, KindDef> = {
  map: {
    icon: MapIcon,
    menu: MapMenu,
    title: (p) => p,
    route: statusPath,
    arrangement: [
      { part: "map" },
      { part: "status-lists", direction: "left", size: 280 },
      { part: "agent-chats", direction: "right", size: 320 },
    ],
    peek: () => ["map", "status-lists", "agent-chats"],
  },
  conversation: {
    icon: ConversationIcon,
    title: (p) => p,
    useName: useConversationName,
    route: (p) => conversationPath(p),
    arrangement: [{ part: "conversation" }, ...SESSION_PARTS],
    later: SESSION_LATER,
    peek: () => ["conversation"],
  },
  session: {
    icon: SessionIcon,
    title: (p) => p,
    useName: useSessionName,
    route: (p) => sessionPath(p),
    arrangement: [{ part: "activity" }, ...SESSION_PARTS],
    later: SESSION_LATER,
    peek: () => ["activity", ...partsOf(SESSION_PARTS)],
  },
  book: {
    icon: BookIcon,
    title: (p) => splitBook(p).book ?? splitBook(p).project,
    useName: useBookName,
    route: (p) => { const { project, book } = splitBook(p); return booksPath(project, book); },
    arrangement: [
      { part: "toc", size: 260 },
      { part: "page", direction: "right" },
      { part: "details", of: "page", direction: "below", size: 220 },
    ],
    peek: () => ["toc", "page", "details"],
  },
  work: {
    icon: WorkItemIcon,
    title: (p) => p,
    route: workPath,
    arrangement: [
      { part: "item" },
      { part: "books", direction: "right", size: 420 },
      { part: "log", of: "item", direction: "below", size: 280 },
      { part: "details", of: "books", direction: "below", size: 220 },
      { part: "spec", of: "details", or: "books", direction: "below", size: 260 },
    ],
    later: ["log", "details", "spec"],
    // The log hides itself in a peek of a unit with no work log (LogPart).
    peek: () => ["item", "log"],
    wrap: WorkEditProvider,
  },
};

// The stage's floating windows (the architecture book's stage page, The
// floating work item): a thing a tab opens over the stage, as a floating
// group of the stage's own, whose id is <float>:<param>. Each area's come
// from its own folder's parts.tsx. The stage saves none: a route names
// each, and opens it again.

export const FLOAT_KINDS = ["district", "ticket", "item"] as const;
export type FloatKind = (typeof FLOAT_KINDS)[number];
export const isFloatKind = (v: unknown): v is FloatKind => typeof v === "string" && (FLOAT_KINDS as readonly string[]).includes(v);

// FloatProps are what a floating window's component gets: its param, and
// close, which closes it.
export interface FloatProps {
  param: string;
  close(): void;
}

// FloatDef is a float kind's: its title for a param, its component, and the
// size it opens at (FLOAT_SIZE when it has none).
export interface FloatDef {
  title(param: string): string;
  component: ComponentType<FloatProps>;
  size?: { width: number; height: number };
}

export const FLOAT_SIZE = { width: 420, height: 520 };

export const FLOAT_DEFS: Record<FloatKind, FloatDef> = {
  district: { title: (p) => p.slice(p.indexOf("/") + 1), component: DistrictFloat },
  ticket: { title: (p) => p.slice(p.indexOf("/") + 1), component: TicketFloat },
  item: { title: itemFloat.title, component: itemFloat.Float, size: itemFloat.size },
};

// floatId is the id of the floating window float for param; parseFloatId
// is its inverse, null for an id of no float kind or with no param.
export const floatId = (float: FloatKind, param: string) => `${float}:${param}`;

export function parseFloatId(id: string): { float: FloatKind; param: string } | null {
  const i = id.indexOf(":");
  const float = id.slice(0, i);
  return i > 0 && i < id.length - 1 && isFloatKind(float) ? { float, param: id.slice(i + 1) } : null;
}

// partsOfKind is the kind's parts; a peek's are its peek's.
export const partsOfKind = (kind: TabKind, peek = false): Part[] =>
  peek ? KIND_DEFS[kind].peek() : partsOf(KIND_DEFS[kind].arrangement);

// tabId is the id of kind's tab for param; parseTabId is its inverse, null
// for an id of no kind or with no param.
export const tabId = (kind: TabKind, param: string) => `${kind}:${param}`;

export function parseTabId(id: string): { kind: TabKind; param: string } | null {
  const i = id.indexOf(":");
  const kind = id.slice(0, i);
  return i > 0 && i < id.length - 1 && isTabKind(kind) ? { kind, param: id.slice(i + 1) } : null;
}

// partParams are the params of a part of kind as it's laid out: the
// kind's later parts, so a saved arrangement says it knows them (KindDef).
export function partParams(kind: TabKind): { later?: Part[] } {
  const later = KIND_DEFS[kind].later;
  return later ? { later } : {};
}

// knownLater is the later parts a saved arrangement's parts were laid out
// knowing: those their params name.
export function knownLater(panels: Record<string, { params?: unknown }>): Set<string> {
  const known = new Set<string>();
  for (const p of Object.values(panels)) {
    const later = (p.params as { later?: unknown } | undefined)?.later;
    if (Array.isArray(later)) for (const l of later) if (typeof l === "string") known.add(l);
  }
  return known;
}

// arrange lays out kind's default arrangement in an empty inner dock, with
// only the parts in only (a peek's) when it's given.
export function arrange(api: DockviewApi, kind: TabKind, only?: Part[]): void {
  const first = (): string | undefined => api.panels[0]?.id;
  for (const { part, of, or, direction, size } of KIND_DEFS[kind].arrangement) {
    if (only && !only.includes(part)) continue;
    const ref = [of, or].find((p) => p && api.getPanel(p)) ?? first();
    const sizing = size === undefined ? {} : direction === "below" ? { initialHeight: size } : { initialWidth: size };
    api.addPanel({
      id: part, component: part, title: PART_DEFS[part].title, params: partParams(kind),
      ...(ref && direction ? { position: { referencePanel: ref, direction } } : {}),
      ...(ref ? sizing : {}),
      ...(direction === "within" ? { inactive: true } : {}),
    });
  }
}
