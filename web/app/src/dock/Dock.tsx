import "dockview-react/dist/styles/dockview.css";
import "./dock.css";
import { ActionIcon, Menu, Tooltip } from "@mantine/core";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type FunctionComponent, type ReactNode } from "react";
import {
  DockviewReact, type AddPanelOptions, type DockviewApi, type DockviewGroupPanel, type DockviewReadyEvent,
  type IDockviewHeaderActionsProps, type IDockviewPanel, type IDockviewPanelProps,
} from "dockview-react";
import { activated, closedIn, emptyFollow, leaderOf, opensWith, removed, reopened, type Follow } from "./follow";
import { resetLayout as forgetLayout, restoreLayout, saver, type Saver } from "./layout";
import { KINDS, PANELS, panelId, parsePanelId, SESSION_TABS, type Kind } from "./panels";

// The dock (the architecture book's member-tabs.md, The dock): the user
// area's main on a wide screen, built on dockview. DockProvider holds it,
// Dock draws it, and useDock opens its panels. Shell mounts it on a wide
// screen, with DockRoute.

// Params are what a panel's dockview params hold: its param (a single-panel
// kind's too: work-item's key), and the location a books or map panel shows
// (DockRoute's PanelRef.at).
interface Params { param?: string; at?: string }

export interface OpenOptions {
  at?: string;
  // group opens the panel in that group (a group's +).
  group?: DockviewGroupPanel;
}

export interface DockValue {
  // open brings the panel of kind for param forward, or adds it at its
  // kind's place (member-tabs.md, Opening a panel).
  open(kind: Kind, param?: string, opts?: OpenOptions): void;
  // resetLayout forgets the saved layout and lays out the default.
  resetLayout(): void;
  api: DockviewApi | null;
  // follow is the dock's follow state (follow.ts): the panels in the order
  // they were last active, and the followers the person closed. A follower
  // panel finds its leader in it with leaderOf.
  follow: Follow;
}

interface DockState extends DockValue {
  attach(api: DockviewApi): () => void;
}

const DockContext = createContext<DockState | null>(null);

export function useDock(): DockValue {
  const d = useContext(DockContext);
  if (!d) throw new Error("useDock outside DockProvider");
  return d;
}

const titleOf = (kind: Kind, param?: string) => (param ? `${PANELS[kind].title} · ${param}` : PANELS[kind].title);
const kindOf = (p: IDockviewPanel) => parsePanelId(p.id)?.kind;
const isGrid = (g: DockviewGroupPanel) => g.api.location.type === "grid";
const holds = (g: DockviewGroupPanel, test: (k: Kind) => boolean) => g.panels.some((p) => { const k = kindOf(p); return k !== undefined && test(k); });

// mainGroup is the main group: that of the last active panel of a main
// kind, else the largest grid group that holds no edge or follower panel,
// else the largest that holds no edge panel.
function mainGroup(api: DockviewApi, f: Follow): DockviewGroupPanel | undefined {
  for (const id of f.recent) {
    const p = api.getPanel(id);
    const k = p && kindOf(p);
    if (p && k && PANELS[k].place === "main" && isGrid(p.group)) return p.group;
  }
  const grid = api.groups.filter(isGrid).filter((g) => !holds(g, (k) => PANELS[k].place === "edge"));
  const largest = (gs: DockviewGroupPanel[]) =>
    gs.reduce<DockviewGroupPanel | undefined>((m, g) => (!m || g.width * g.height > m.width * m.height ? g : m), undefined);
  return largest(grid.filter((g) => !holds(g, (k) => !!PANELS[k].leaders))) ?? largest(grid);
}

type Where = Pick<AddPanelOptions, "position" | "floating">;

// where is where a new panel of kind goes.
function where(api: DockviewApi, f: Follow, kind: Kind, group?: DockviewGroupPanel): Where {
  if (group) return { position: { referenceGroup: group } };
  const place = PANELS[kind].place;
  const sharing = (kinds: Kind[]) => api.panels.find((p) => { const k = kindOf(p); return k !== undefined && k !== kind && kinds.includes(k); });
  const edge = sharing(KINDS.filter((k) => PANELS[k].place === "edge"));
  const main = mainGroup(api, f);
  if (place === "edge") {
    if (edge) return { position: { referenceGroup: edge.group } };
    return api.groups.length ? { position: { direction: "left" } } : {};
  }
  if (place === "main") {
    if (main) return { position: { referenceGroup: main } };
    return edge ? { position: { referenceGroup: edge.group, direction: "right" } } : {};
  }
  const leaderId = leaderOf(f, kind);
  const leader = leaderId ? api.getPanel(leaderId)?.group : main;
  if (place === "float") {
    const box = leader?.api.boundingBox;
    return { floating: { width: 480, height: 560, ...(box && box.width > 0 ? { x: box.left + 24, y: box.top + 24 } : {}) } };
  }
  if (SESSION_TABS.includes(kind)) {
    const tab = sharing(SESSION_TABS);
    if (tab) return { position: { referenceGroup: tab.group } };
  }
  if (!leader) return {};
  return { position: { referenceGroup: leader, direction: place } };
}

// defaultLayout is the rail on the left, then the main group with
// session-info under it (member-tabs.md, The saved layout).
function defaultLayout(api: DockviewApi) {
  const rail = api.addPanel({ id: "rail", component: "rail", title: titleOf("rail"), params: {}, initialWidth: 300 });
  const main = api.addGroup({ referenceGroup: rail.group, direction: "right" });
  api.addPanel({
    id: "session-info", component: "session-info", title: titleOf("session-info"), params: {},
    position: { referenceGroup: main, direction: "below" }, initialHeight: 220, inactive: true,
  });
}

export function DockProvider({ children }: { children: ReactNode }) {
  const [api, setApi] = useState<DockviewApi | null>(null);
  // follow is read at once by open; followed is its copy that redraws the
  // panels that read it.
  const follow = useRef<Follow>(emptyFollow);
  const [followed, setFollowed] = useState<Follow>(emptyFollow);
  const keep = useCallback((f: Follow) => {
    follow.current = f;
    setFollowed(f);
  }, []);
  // quiet is set while the dock, not the person, removes panels.
  const quiet = useRef(false);
  const attached = useRef<DockviewApi | null>(null);
  const pending = useRef<[Kind, string | undefined, OpenOptions | undefined][]>([]);

  const openIn = useCallback((api: DockviewApi, kind: Kind, param?: string, opts: OpenOptions = {}) => {
    const def = PANELS[kind];
    if (def.param && !param) return;
    const id = panelId(kind, param);
    const have = api.getPanel(id);
    if (have) {
      // A single-panel kind with a param (work-item) shows the last one.
      const params = (have.params ?? {}) as Params;
      const next: Params = { ...params, ...(param ? { param } : {}), ...(opts.at ? { at: opts.at } : {}) };
      if (next.param !== params.param || next.at !== params.at) {
        have.api.updateParameters(next);
        have.api.setTitle(titleOf(kind, next.param));
      }
      have.api.setActive();
      return;
    }
    keep(reopened(follow.current, kind));
    const params: Params = { param, at: opts.at };
    api.addPanel({ id, component: kind, title: titleOf(kind, param), params, ...where(api, follow.current, kind, opts.group) } as AddPanelOptions);
    keep(activated(follow.current, id));
    for (const k of opensWith(follow.current, kind)) {
      if (api.getPanel(k)) continue;
      api.addPanel({ id: k, component: k, title: titleOf(k), params: {}, inactive: true, ...where(api, follow.current, k) } as AddPanelOptions);
    }
  }, [keep]);

  const attach = useCallback((api: DockviewApi) => {
    quiet.current = true;
    let f: Follow = restoreLayout(api, defaultLayout) ? { ...emptyFollow, closed: closedIn(api.panels.map((p) => p.id)) } : emptyFollow;
    // A restored layout keeps no order: each group's front panel counts as
    // active, then the active panel last.
    for (const g of api.groups) if (g.activePanel) f = activated(f, g.activePanel.id);
    if (api.activePanel) f = activated(f, api.activePanel.id);
    keep(f);
    quiet.current = false;
    const save: Saver = saver(() => api.toJSON());
    const subs = [
      api.onDidLayoutChange(() => save.schedule()),
      api.onDidActivePanelChange((e) => { if (e.panel) keep(activated(follow.current, e.panel.id)); }),
      api.onDidRemovePanel((p) => {
        // A move removes a panel and adds it back: only one gone for good
        // counts.
        const byPerson = !quiet.current;
        queueMicrotask(() => { if (!api.getPanel(p.id)) keep(removed(follow.current, p.id, byPerson)); });
      }),
    ];
    attached.current = api;
    setApi(api);
    for (const [k, p, o] of pending.current.splice(0)) openIn(api, k, p, o);
    return () => {
      for (const s of subs) s.dispose();
      save.flush();
      attached.current = null;
      setApi(null);
    };
  }, [openIn, keep]);

  // open and resetLayout read the attached api from a ref, so they keep
  // their identity while the follow state changes.
  const open = useCallback<DockValue["open"]>((kind, param, opts) => {
    const api = attached.current;
    if (api) openIn(api, kind, param, opts);
    else pending.current.push([kind, param, opts]);
  }, [openIn]);

  const resetLayout = useCallback(() => {
    forgetLayout();
    const api = attached.current;
    if (!api) return;
    quiet.current = true;
    api.clear();
    defaultLayout(api);
    quiet.current = false;
    keep(emptyFollow);
  }, [keep]);

  const value = useMemo<DockState>(() => ({ api, follow: followed, attach, open, resetLayout }), [api, followed, attach, open, resetLayout]);

  return <DockContext.Provider value={value}>{children}</DockContext.Provider>;
}

// components are dockview's components, one per kind: the kind's component
// with the panel's param. They're made on first use: a kind's module that
// uses useDock imports this one while panels.tsx is still loading.
let components: Record<string, FunctionComponent<IDockviewPanelProps<Params>>> | undefined;
const dockComponents = () => (components ??= Object.fromEntries(KINDS.map((k) => {
  const C = PANELS[k].component;
  const Panel = ({ params }: IDockviewPanelProps<Params>) => <C param={params?.param} />;
  Panel.displayName = `DockPanel(${k})`;
  return [k, Panel];
})));

const theme = { name: "jam", className: "dockview-theme-jam" };

// Dock draws the dock of the DockProvider it's under.
export function Dock() {
  const d = useContext(DockContext);
  if (!d) throw new Error("Dock outside DockProvider");
  const { attach } = d;
  const detach = useRef<(() => void) | null>(null);
  const onReady = useCallback((e: DockviewReadyEvent) => {
    detach.current?.();
    detach.current = attach(e.api);
  }, [attach]);
  useEffect(() => () => { detach.current?.(); detach.current = null; }, []);
  return (
    <DockviewReact
      className="jam-dock"
      theme={theme}
      components={dockComponents()}
      onReady={onReady}
      rightHeaderActionsComponent={GroupActions}
    />
  );
}

// GroupActions are a group header's actions: + opens a single-panel kind
// that isn't open in this group, and ⧉ floats the group, or docks a
// floating one back in the main group.
function GroupActions({ group, containerApi }: IDockviewHeaderActionsProps) {
  const floating = group.api.location.type === "floating";
  const toggleFloat = () => {
    if (!floating) {
      containerApi.addFloatingGroup(group);
      return;
    }
    const main = mainGroup(containerApi, emptyFollow);
    group.api.moveTo(main ? { group: main } : { position: "right" });
  };
  return (
    <div className="jam-dock-actions">
      <Menu position="bottom-end" withinPortal>
        <Menu.Target>
          <ActionIcon variant="subtle" size="sm" aria-label="Open a panel">+</ActionIcon>
        </Menu.Target>
        <Menu.Dropdown>
          <Closed group={group} containerApi={containerApi} />
        </Menu.Dropdown>
      </Menu>
      <Tooltip label={floating ? "Dock" : "Float"}>
        <ActionIcon variant="subtle" size="sm" aria-label={floating ? "Dock" : "Float"} onClick={toggleFloat}>⧉</ActionIcon>
      </Tooltip>
    </div>
  );
}

// Closed is the + menu's items, worked out as it opens: dockview redraws a
// header only when its own group changes, and a panel opens or closes in
// any group.
function Closed({ group, containerApi }: Pick<IDockviewHeaderActionsProps, "group" | "containerApi">) {
  const d = useContext(DockContext);
  const closed = KINDS.filter((k) => !PANELS[k].param && !containerApi.getPanel(k));
  if (closed.length === 0) return <Menu.Label>Every panel is open</Menu.Label>;
  return closed.map((k) => (
    <Menu.Item key={k} onClick={() => d?.open(k, undefined, { group })}>{PANELS[k].title}</Menu.Item>
  ));
}
