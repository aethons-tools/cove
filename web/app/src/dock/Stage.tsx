import "dockview-react/dist/styles/dockview.css";
import "./dock.css";
import { ActionIcon, Button, Tooltip } from "@mantine/core";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import {
  DockviewReact, getPanelData, type AddPanelOptions, type DockviewApi, type DockviewReadyEvent,
  type IDockviewHeaderActionsProps, type IDockviewPanelHeaderProps, type IDockviewPanelProps, type SerializedDockview,
} from "dockview-react";
import { Inner } from "./Inner";
import { isTabKind, KIND_DEFS, parseTabId, tabId, type TabKind } from "./kinds";
import { loadStage, resetLayout as forgetLayouts, restoreFrom, stageSaver } from "./layout";
import { mainGroup, PEEK, pinnedAt, planOpen, planPeek, togglePin, type StageSnap } from "./open";
import { TabContext, type TabParams } from "./tab";

// The stage (the architecture book's stage page, The stage): the user area's
// dock on a wide screen, whose tabs are the things a member opens, each tab's
// content an inner dock of its parts (Inner.tsx). StageProvider holds it,
// Stage draws it, and useStage opens its tabs and its peek.

export type How = "tab" | "peek";

export interface OpenOptions {
  // session is whether a conversation has a session (its peek's parts).
  session?: boolean;
}

export interface StageValue {
  // open opens kind's param in a tab or the peek (open.ts has the rules).
  open(kind: TabKind, param: string, how?: How, opts?: OpenOptions): void;
  // closePeek closes the peek, if there is one.
  closePeek(): void;
  // resetLayout forgets the saved layouts and lays out the default.
  resetLayout(): void;
  api: DockviewApi | null;
}

interface StageState extends StageValue {
  attach(api: DockviewApi): () => void;
}

const StageContext = createContext<StageState | null>(null);

export function useStage(): StageValue {
  const s = useContext(StageContext);
  if (!s) throw new Error("useStage outside StageProvider");
  return s;
}

const paramsOf = (api: DockviewApi, id: string) => api.getPanel(id)?.params as TabParams | undefined;

// snapshot is the stage as open.ts's rules see it.
function snapshot(api: DockviewApi, recent: string[]): StageSnap {
  const peek = paramsOf(api, PEEK);
  return {
    tabs: api.panels.filter((p) => p.id !== PEEK).map((p) => ({
      id: p.id, pinned: !!(p.params as TabParams | undefined)?.pinned, group: p.group.id, index: p.group.panels.indexOf(p),
    })),
    groups: api.groups.map((g) => ({ id: g.id, grid: g.api.location.type === "grid", area: g.width * g.height })),
    recent,
    ...(peek ? { peek: tabId(peek.kind, peek.param) } : {}),
  };
}

// holdsTabs is whether every panel of a saved stage layout is a tab of a
// kind this release has, with a param: a layout with another (a kind
// renamed or removed since) is refused, as one fromJSON refuses is.
export const holdsTabs = (layout: SerializedDockview) =>
  Object.values(layout.panels ?? {}).every((p) => {
    const params = p.params as Partial<TabParams> | undefined;
    return isTabKind(params?.kind) && typeof params?.param === "string" && params.param !== "";
  });

const tabOptions = (kind: TabKind, param: string): Pick<AddPanelOptions, "id" | "component" | "title" | "params"> => ({
  id: tabId(kind, param), component: "tab", title: KIND_DEFS[kind].title(param),
  params: { kind, param, pinned: pinnedAt(kind) } satisfies TabParams,
});

export function StageProvider({ home, children }: { home?: string; children: ReactNode }) {
  const [api, setApi] = useState<DockviewApi | null>(null);
  const attached = useRef<DockviewApi | null>(null);
  // recent is the tabs' ids, the last active first.
  const recent = useRef<string[]>([]);
  const homeRef = useRef(home);
  const pending = useRef<Parameters<StageValue["open"]>[]>([]);

  // ensureMap adds the home project's map tab, first in the main group,
  // when the stage has none.
  const ensureMap = useCallback((api: DockviewApi) => {
    const project = homeRef.current;
    if (!project || api.panels.some((p) => parseTabId(p.id)?.kind === "map")) return;
    const main = mainGroup(snapshot(api, recent.current));
    const group = main ? api.getGroup(main) : undefined;
    api.addPanel({ ...tabOptions("map", project), ...(group ? { position: { referenceGroup: group, index: 0 } } : {}) } as AddPanelOptions);
  }, []);

  const openIn = useCallback((api: DockviewApi, kind: TabKind, param: string, how: How = "tab", opts: OpenOptions = {}) => {
    if (!param) return;
    if (how === "peek") {
      const plan = planPeek(snapshot(api, recent.current), kind, param);
      if (plan.op === "keep") return;
      if (plan.close) api.getPanel(plan.close)?.api.close();
      const box = api.activeGroup?.api.boundingBox;
      const p = api.addPanel({
        id: PEEK, component: "tab", title: KIND_DEFS[kind].title(param),
        params: { kind, param, peek: true, session: !!opts.session } satisfies TabParams,
        floating: { width: 560, height: 640, ...(box && box.width > 0 ? { x: box.left + 48, y: box.top + 48 } : {}) },
      });
      p.group.locked = "no-drop-target";
      return;
    }
    const plan = planOpen(snapshot(api, recent.current), kind, param);
    if (plan.op === "front") {
      api.getPanel(plan.id)?.api.setActive();
      return;
    }
    const group = plan.group ? api.getGroup(plan.group) : undefined;
    // The new tab goes in first: removing a group's last tab removes the
    // group.
    api.addPanel({ ...tabOptions(kind, param), ...(group ? { position: { referenceGroup: group, ...(plan.op === "replace" ? { index: plan.index } : {}) } } : {}) } as AddPanelOptions);
    if (plan.op === "replace") api.getPanel(plan.old)?.api.close();
  }, []);

  const defaultLayout = useCallback((api: DockviewApi) => ensureMap(api), [ensureMap]);

  const attach = useCallback((api: DockviewApi) => {
    const saved = loadStage();
    restoreFrom(api, saved && holdsTabs(saved) ? saved : null, defaultLayout);
    // A peek isn't saved, but an old layout may hold one.
    api.getPanel(PEEK)?.api.close();
    ensureMap(api);
    // A restored layout keeps no order: each group's front tab counts as
    // active, then the active tab last.
    const front = api.groups.map((g) => g.activePanel?.id);
    recent.current = [api.activePanel?.id, ...front.reverse()].filter((id): id is string => !!id && id !== PEEK)
      .filter((id, i, all) => all.indexOf(id) === i);
    const save = stageSaver(() => api.toJSON(), PEEK);
    const subs = [
      api.onDidLayoutChange(() => save.schedule()),
      api.onDidActivePanelChange((e) => {
        const id = e.panel?.id;
        if (id && id !== PEEK) recent.current = [id, ...recent.current.filter((r) => r !== id)];
      }),
      api.onDidRemovePanel((p) => {
        queueMicrotask(() => { if (!api.getPanel(p.id)) recent.current = recent.current.filter((r) => r !== p.id); });
      }),
      // The peek stays a peek: it's dropped nowhere, and nothing is dropped
      // in it (its group is locked).
      api.onWillDrop((e) => {
        const data = getPanelData();
        const peekGroup = api.getPanel(PEEK)?.group.id;
        if (data && (data.panelId === PEEK || (data.panelId === null && data.groupId === peekGroup))) e.preventDefault();
      }),
    ];
    attached.current = api;
    setApi(api);
    for (const args of pending.current.splice(0)) openIn(api, ...args);
    return () => {
      for (const s of subs) s.dispose();
      save.flush();
      attached.current = null;
      setApi(null);
    };
  }, [defaultLayout, ensureMap, openIn]);

  useEffect(() => {
    homeRef.current = home;
    if (attached.current) ensureMap(attached.current);
  }, [home, ensureMap]);

  const open = useCallback<StageValue["open"]>((...args) => {
    const api = attached.current;
    if (api) openIn(api, ...args);
    else pending.current.push(args);
  }, [openIn]);

  const closePeek = useCallback(() => { attached.current?.getPanel(PEEK)?.api.close(); }, []);

  const resetLayout = useCallback(() => {
    forgetLayouts();
    const api = attached.current;
    if (!api) return;
    api.clear();
    recent.current = [];
    defaultLayout(api);
  }, [defaultLayout]);

  const value = useMemo<StageState>(() => ({ api, attach, open, closePeek, resetLayout }), [api, attach, open, closePeek, resetLayout]);
  return <StageContext.Provider value={value}>{children}</StageContext.Provider>;
}

// TabPanel is a stage panel's content: the tab's (or the peek's) inner
// dock, under its tab state.
function TabPanel({ params, api }: IDockviewPanelProps<TabParams>) {
  const tab = useMemo(() => ({ params, setParams: (patch: Record<string, unknown>) => api.updateParameters(patch) }), [params, api]);
  if (!isTabKind(params.kind) || !params.param) return null;
  return (
    <TabContext.Provider value={tab}>
      <Inner kind={params.kind} param={params.param} peek={!!params.peek} session={!!params.session} />
    </TabContext.Provider>
  );
}

const components = { tab: TabPanel };

// StageTab is a tab's header: the kind's icon, the title (in italics when
// unpinned), the pin button, and ×. A map tab is always pinned, with
// neither; the peek has neither, its group's header having its own.
function StageTab({ api, params }: IDockviewPanelHeaderProps<TabParams>) {
  const subscribe = useCallback((f: () => void) => { const sub = api.onDidTitleChange(f); return () => sub.dispose(); }, [api]);
  const title = useSyncExternalStore(subscribe, () => api.title);
  const def = KIND_DEFS[params.kind];
  if (!def) return <div className="jam-stage-tab">{title}</div>;
  const map = params.kind === "map";
  const fixed = map || params.peek;
  return (
    <div className="jam-stage-tab" data-unpinned={params.pinned || params.peek ? undefined : ""}>
      <span className="jam-stage-tab-icon" aria-hidden>{def.icon}</span>
      <span className="jam-stage-tab-title">{title}</span>
      {!fixed && (
        <ActionIcon
          variant="subtle" size="xs" aria-label={params.pinned ? "Unpin" : "Pin"} aria-pressed={!!params.pinned}
          onPointerDown={(e) => e.stopPropagation()}
          onClick={(e) => { e.stopPropagation(); api.updateParameters({ pinned: togglePin(params.kind, !!params.pinned) }); }}
        >
          {params.pinned ? "●" : "○"}
        </ActionIcon>
      )}
      {!fixed && (
        <ActionIcon
          variant="subtle" size="xs" aria-label="Close tab"
          onPointerDown={(e) => e.stopPropagation()}
          onClick={(e) => { e.stopPropagation(); api.close(); }}
        >
          ×
        </ActionIcon>
      )}
    </div>
  );
}

// StageActions are a stage group's header actions: the peek's Open in tab
// and ×; any other group's ⧉, which floats it, or docks a floating one back
// in the main group.
function StageActions({ group, containerApi }: IDockviewHeaderActionsProps) {
  const s = useContext(StageContext);
  const peek = group.panels.find((p) => p.id === PEEK);
  if (peek) {
    const { kind, param } = peek.params as TabParams;
    return (
      <div className="jam-dock-actions">
        <Button variant="subtle" size="compact-xs" onClick={() => { s?.closePeek(); s?.open(kind, param, "tab"); }}>Open in tab</Button>
        <ActionIcon variant="subtle" size="sm" aria-label="Close peek" onClick={() => s?.closePeek()}>×</ActionIcon>
      </div>
    );
  }
  const floating = group.api.location.type === "floating";
  const toggleFloat = () => {
    if (!floating) {
      containerApi.addFloatingGroup(group);
      return;
    }
    const main = mainGroup(snapshot(containerApi, []));
    const to = containerApi.groups.find((g) => g.id === main);
    group.api.moveTo(to ? { group: to } : { position: "right" });
  };
  return (
    <div className="jam-dock-actions">
      <Tooltip label={floating ? "Dock" : "Float"}>
        <ActionIcon variant="subtle" size="sm" aria-label={floating ? "Dock" : "Float"} onClick={toggleFloat}>⧉</ActionIcon>
      </Tooltip>
    </div>
  );
}

const theme = { name: "jam", className: "dockview-theme-jam" };

// Stage draws the stage of the StageProvider it's under. Escape closes the
// peek.
export function Stage() {
  const s = useContext(StageContext);
  if (!s) throw new Error("Stage outside StageProvider");
  const { attach, closePeek } = s;
  const detach = useRef<(() => void) | null>(null);
  const onReady = useCallback((e: DockviewReadyEvent) => {
    detach.current?.();
    detach.current = attach(e.api);
  }, [attach]);
  useEffect(() => () => { detach.current?.(); detach.current = null; }, []);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => { if (e.key === "Escape" && !e.defaultPrevented) closePeek(); };
    document.addEventListener("keydown", onKey);
    return () => document.removeEventListener("keydown", onKey);
  }, [closePeek]);
  return (
    <DockviewReact
      className="jam-dock jam-stage"
      theme={theme}
      components={components}
      defaultTabComponent={StageTab}
      onReady={onReady}
      rightHeaderActionsComponent={StageActions}
    />
  );
}
