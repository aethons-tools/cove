import "dockview-react/dist/styles/dockview.css";
import "./dock.css";
import { ActionIcon, Button, Tooltip } from "@mantine/core";
import { useCallback, useContext, useEffect, useMemo, useRef, useState, useSyncExternalStore, type ReactNode } from "react";
import {
  DockviewReact, getPanelData, type AddPanelOptions, type DockviewApi, type DockviewReadyEvent,
  type IDockviewHeaderActionsProps, type IDockviewPanelHeaderProps, type IDockviewPanelProps, type SerializedDockview,
} from "dockview-react";
import { Inner } from "./Inner";
import { FLOAT_DEFS, FLOAT_SIZE, floatId, isFloatKind, isTabKind, KIND_DEFS, parseFloatId, parseTabId, tabId, type FloatKind, type TabKind } from "./kinds";
import { fitBox, floatAt, floatBoxes, loadStage, resetLayout as forgetLayouts, restoreFrom, saveFloat, saver, stageSaver, type Box, type Saver } from "./layout";
import { mainGroup, PEEK, pinnedAt, planOpen, planPeek, togglePin, type StageSnap } from "./open";
import { StageContext, type How, type OpenOptions, type StageState, type StageValue } from "./context";
import { TabContext, type TabParams } from "./tab";
import { CloseIcon, DockIcon, FloatIcon, PinIcon, PinnedIcon } from "../icons";

// The stage (the architecture book's stage page, The stage): the user area's
// dock on a wide screen, whose tabs are the things a member opens, each tab's
// content an inner dock of its parts (Inner.tsx). StageProvider holds it,
// Stage draws it, and useStage opens its tabs and its peek.

export { useStage, type How, type OpenOptions, type StageValue } from "./context";

const paramsOf = (api: DockviewApi, id: string) => api.getPanel(id)?.params as TabParams | undefined;

// FloatParams are a floating window's dockview params: its float kind and
// param.
interface FloatParams { float: FloatKind; param: string }

// snapshot is the stage as open.ts's rules see it: its tabs, without the
// peek or the floating windows.
function snapshot(api: DockviewApi, recent: string[]): StageSnap {
  const peek = paramsOf(api, PEEK);
  return {
    tabs: api.panels.filter((p) => p.id !== PEEK && !parseFloatId(p.id)).map((p) => ({
      id: p.id, pinned: !!(p.params as TabParams | undefined)?.pinned, group: p.group.id, index: p.group.panels.indexOf(p),
    })),
    groups: api.groups.map((g) => ({ id: g.id, grid: g.api.location.type === "grid", area: g.width * g.height })),
    recent,
    ...(peek ? { peek: tabId(peek.kind, peek.param) } : {}),
  };
}

// holdsTabs is whether every panel of a saved stage layout is a tab of a
// kind this release has, or a floating window docked in a group with tabs,
// with a param: a layout with another (a kind renamed or removed since) is
// refused, as one fromJSON refuses is. A floating window of a kind this
// release lacks doesn't refuse it: restoring closes every floating window.
export const holdsTabs = (layout: SerializedDockview) =>
  Object.values(layout.panels ?? {}).every((p) => {
    const params = p.params as Partial<TabParams & FloatParams> | undefined;
    return (isTabKind(params?.kind) || isFloatParams(params)) && typeof params?.param === "string" && params.param !== "";
  });

// isFloatParams is whether a panel's params are a floating window's, of
// any kind.
const isFloatParams = (params: unknown) =>
  typeof (params as Partial<FloatParams> | undefined)?.float === "string";

// withoutFloats is the stage's layout without its floating groups of
// floating windows alone: a route names each, and opens it again. One
// docked in a group with tabs is saved, and closed when it's restored.
export function withoutFloats(layout: SerializedDockview): SerializedDockview {
  const gone = (layout.floatingGroups ?? []).filter((f) => f.data?.views.length && f.data.views.every((v) => isFloatParams(layout.panels?.[v]?.params)));
  if (gone.length === 0) return layout;
  const panels = { ...layout.panels };
  for (const f of gone) for (const v of f.data?.views ?? []) delete panels[v];
  const out: SerializedDockview = { ...layout, panels, floatingGroups: layout.floatingGroups!.filter((f) => !gone.includes(f)) };
  if (gone.some((f) => f.data?.id === out.activeGroup)) delete out.activeGroup;
  return out;
}

// windowId is the id a floating window's box is saved by (layout.ts,
// jam-floats): the peek's thing's tab id, or a floating window's own id;
// undefined for a tab.
function windowId(id: string, params: unknown): string | undefined {
  if (id === PEEK) {
    const p = params as Partial<TabParams> | undefined;
    return isTabKind(p?.kind) && p.param ? tabId(p.kind, p.param) : undefined;
  }
  return isFloatParams(params) ? id : undefined;
}

// openBox is where the floating window id opens on api's stage: at its
// saved box, no further left than left when given, fitted inside the stage,
// else at fallback.
function openBox(api: DockviewApi, id: string, fallback: Partial<Box>, left?: number): Partial<Box> {
  const box = floatAt(id)?.box;
  return box ? fitBox(left === undefined ? box : { ...box, x: Math.max(box.x, left) }, { width: api.width, height: api.height }) : fallback;
}

const sameBox = (a: Box | undefined, b: Box) => !!a && a.x === b.x && a.y === b.y && a.width === b.width && a.height === b.height;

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
  // pending is what asks to open before the stage is drawn.
  const pending = useRef<((api: DockviewApi) => void)[]>([]);

  // ensureMap adds the home project's map tab, first in the main group,
  // when the stage has none; behind the tab in front, when there is one.
  const ensureMap = useCallback((api: DockviewApi) => {
    const project = homeRef.current;
    if (!project || api.panels.some((p) => parseTabId(p.id)?.kind === "map")) return;
    const main = mainGroup(snapshot(api, recent.current));
    const group = main ? api.getGroup(main) : undefined;
    api.addPanel({
      ...tabOptions("map", project), ...(group ? { position: { referenceGroup: group, index: 0 } } : {}), ...(api.activePanel ? { inactive: true } : {}),
    } as AddPanelOptions);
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
        floating: openBox(api, tabId(kind, param), {
          width: 560, height: 640,
          ...(box && box.width > 0 ? { x: Math.max(box.left + 48, opts.left ?? 0), y: box.top + 48 } : opts.left ? { x: opts.left, y: 48 } : {}),
        }, opts.left),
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

  const floatIn = useCallback((api: DockviewApi, kind: FloatKind, param: string) => {
    if (!param) return;
    const id = floatId(kind, param);
    const open = api.getPanel(id);
    if (open) {
      open.api.setActive();
      return;
    }
    const box = api.activeGroup?.api.boundingBox;
    api.addPanel({
      id, component: "float", title: FLOAT_DEFS[kind].title(param), params: { float: kind, param } satisfies FloatParams,
      floating: openBox(api, id, { ...(FLOAT_DEFS[kind].size ?? FLOAT_SIZE), ...(box && box.width > 0 ? { x: box.left + 24, y: box.top + 24 } : {}) }),
    });
  }, []);

  const defaultLayout = useCallback((api: DockviewApi) => ensureMap(api), [ensureMap]);

  const attach = useCallback((api: DockviewApi) => {
    const saved = loadStage();
    restoreFrom(api, saved && holdsTabs(saved) ? saved : null, defaultLayout);
    // A peek isn't saved, but an old layout may hold one; a floating window
    // docked with tabs is, and its route opens it again.
    api.getPanel(PEEK)?.api.close();
    for (const p of api.panels.filter((p) => isFloatParams(p.params))) p.api.close();
    ensureMap(api);
    // A restored layout keeps no order: each group's front tab counts as
    // active, then the active tab last.
    const front = api.groups.map((g) => g.activePanel?.id);
    recent.current = [api.activePanel?.id, ...front.reverse()].filter((id): id is string => !!id && id !== PEEK)
      .filter((id, i, all) => all.indexOf(id) === i);
    const save = stageSaver(() => withoutFloats(api.toJSON()), PEEK);
    const boxes = boxSavers(api);
    const subs = [
      api.onDidLayoutChange(() => { save.schedule(); boxes.changed(); }),
      api.onDidActivePanelChange((e) => {
        const id = e.panel?.id;
        if (id && id !== PEEK) recent.current = [id, ...recent.current.filter((r) => r !== id)];
      }),
      api.onDidRemovePanel((p) => {
        boxes.closed(p.id);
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
    for (const f of pending.current.splice(0)) f(api);
    return () => {
      for (const s of subs) s.dispose();
      save.flush();
      boxes.flush();
      attached.current = null;
      setApi(null);
    };
  }, [defaultLayout, ensureMap]);

  useEffect(() => {
    homeRef.current = home;
    if (attached.current) ensureMap(attached.current);
  }, [home, ensureMap]);

  const whenAttached = useCallback((f: (api: DockviewApi) => void) => {
    const api = attached.current;
    if (api) f(api);
    else pending.current.push(f);
  }, []);

  const open = useCallback<StageValue["open"]>((...args) => whenAttached((api) => openIn(api, ...args)), [whenAttached, openIn]);

  const float = useCallback<StageValue["float"]>((...args) => whenAttached((api) => floatIn(api, ...args)), [whenAttached, floatIn]);

  const closePeek = useCallback(() => { attached.current?.getPanel(PEEK)?.api.close(); }, []);

  const resetLayout = useCallback(() => {
    forgetLayouts();
    const api = attached.current;
    if (!api) return;
    api.clear();
    recent.current = [];
    defaultLayout(api);
  }, [defaultLayout]);

  const value = useMemo<StageState>(() => ({ api, attach, open, closePeek, float, resetLayout }), [api, attach, open, closePeek, float, resetLayout]);
  return <StageContext.Provider value={value}>{children}</StageContext.Provider>;
}

// boxSavers saves the box of each floating window on api's stage when it
// moves or resizes, each at most once every SAVE_MS (layout.ts, jam-floats):
// changed reads the floating windows' boxes after a layout change (a
// window's first box, the one it opened at, isn't saved), closed
// saves a closing window's pending box now, and flush every pending one.
function boxSavers(api: DockviewApi) {
  // seen is each open window's last box, by its panel's id; savers its
  // saver, and its saved id.
  const seen = new Map<string, Box>();
  const savers = new Map<string, { id: string; save: Saver }>();
  const read = () => {
    const open = api.panels.filter((p) => p.group.api.location.type === "floating" && windowId(p.id, p.params));
    const boxes = open.length ? floatBoxes(api.toJSON(), { width: api.width, height: api.height }) : new Map<string, Box>();
    return open.flatMap((p) => { const box = boxes.get(p.id); return box ? [{ p, box }] : []; });
  };
  return {
    changed() {
      for (const { p, box } of read()) {
        const id = windowId(p.id, p.params)!;
        const was = seen.get(p.id);
        seen.set(p.id, box);
        if (!was || sameBox(was, box)) continue;
        let s = savers.get(p.id);
        if (s?.id !== id) {
          s?.save.flush();
          s = { id, save: saver(() => seen.get(p.id), (b) => { if (b) saveFloat(id, { box: b }); }) };
          savers.set(p.id, s);
        }
        s.save.schedule();
      }
    },
    closed(panel: string) {
      savers.get(panel)?.save.flush();
      savers.delete(panel);
      seen.delete(panel);
    },
    flush() { for (const s of savers.values()) s.save.flush(); },
  };
}

// TabPanel is a stage panel's content: the tab's (or the peek's) inner
// dock, under its tab state and, in a tab, its kind's wrap.
function TabPanel({ params, api }: IDockviewPanelProps<TabParams>) {
  const subscribe = useCallback((f: () => void) => { const sub = api.onDidVisibilityChange(f); return () => sub.dispose(); }, [api]);
  const visible = useSyncExternalStore(subscribe, () => api.isVisible);
  const tab = useMemo(() => ({ params, visible, setParams: (patch: Record<string, unknown>) => api.updateParameters(patch) }), [params, visible, api]);
  if (!isTabKind(params.kind) || !params.param) return null;
  const inner = <Inner kind={params.kind} param={params.param} peek={!!params.peek} session={!!params.session} />;
  // A peek shows none of the parts a wrap is for (a work peek's item and log).
  const Wrap = params.peek ? undefined : KIND_DEFS[params.kind].wrap;
  return <TabContext.Provider value={tab}>{Wrap ? <Wrap param={params.param}>{inner}</Wrap> : inner}</TabContext.Provider>;
}

// FloatPanel is a floating window's content: its float kind's component.
function FloatPanel({ params, api }: IDockviewPanelProps<FloatParams>) {
  if (!isFloatKind(params.float) || !params.param) return null;
  const C = FLOAT_DEFS[params.float].component;
  return <C param={params.param} close={() => api.close()} />;
}

const components = { tab: TabPanel, float: FloatPanel };

const noName = (): string | undefined => undefined;

// StageTab is a tab's header: the kind's icon, the title (in italics when
// unpinned), the kind's menu when it has one, the pin button, and close. A map
// tab is always pinned, with neither; the peek has neither, its group's
// header having its own. A floating window's has its title and close. The
// title is the thing's name once its kind's useName knows it, else the
// kind's title of its id.
function StageTab({ api, params }: IDockviewPanelHeaderProps<TabParams & Partial<FloatParams>>) {
  const subscribe = useCallback((f: () => void) => { const sub = api.onDidTitleChange(f); return () => sub.dispose(); }, [api]);
  const title = useSyncExternalStore(subscribe, () => api.title);
  const def = isFloatKind(params.float) ? undefined : KIND_DEFS[params.kind];
  // A panel's header is its own: its kind, and so the hook, never changes.
  const useName = def?.useName ?? noName;
  const name = useName(params.param, params);
  useEffect(() => { if (name && name !== api.title) api.setTitle(name); }, [api, name]);
  const close = (
    <Tooltip label="Close tab">
      <ActionIcon
        variant="subtle" size="sm" aria-label="Close tab"
        onPointerDown={(e) => e.stopPropagation()}
        onClick={(e) => { e.stopPropagation(); api.close(); }}
      >
        <CloseIcon size={20} />
      </ActionIcon>
    </Tooltip>
  );
  if (isFloatKind(params.float)) return <div className="jam-stage-tab"><span className="jam-stage-tab-title">{title}</span>{close}</div>;
  if (!def) return <div className="jam-stage-tab">{title}</div>;
  const map = params.kind === "map";
  const fixed = map || params.peek;
  return (
    <div className="jam-stage-tab" data-unpinned={params.pinned || params.peek ? undefined : ""}>
      <span className="jam-stage-tab-icon" aria-hidden><def.icon /></span>
      <span className="jam-stage-tab-title">{title}</span>
      {def.menu && !params.peek && <def.menu param={params.param} />}
      {!fixed && (
        <Tooltip label={params.pinned ? "Unpin" : "Pin"}>
          <ActionIcon
            variant="subtle" size="sm" aria-label={params.pinned ? "Unpin" : "Pin"} aria-pressed={!!params.pinned}
            onPointerDown={(e) => e.stopPropagation()}
            onClick={(e) => { e.stopPropagation(); api.updateParameters({ pinned: togglePin(params.kind, !!params.pinned) }); }}
          >
            {params.pinned ? <PinnedIcon size={20} /> : <PinIcon size={20} />}
          </ActionIcon>
        </Tooltip>
      )}
      {!fixed && close}
    </div>
  );
}

// StageActions are a stage group's header actions: the peek's Open in tab
// and close; any other group's Float, which floats it, or Dock, which docks
// a floating one back in the main group.
function StageActions({ group, containerApi }: IDockviewHeaderActionsProps) {
  const s = useContext(StageContext);
  const peek = group.panels.find((p) => p.id === PEEK);
  if (peek) {
    const { kind, param } = peek.params as TabParams;
    return (
      <div className="jam-dock-actions">
        <Button variant="subtle" size="compact-xs" onClick={() => { s?.closePeek(); s?.open(kind, param, "tab"); }}>Open in tab</Button>
        <Tooltip label="Close peek">
          <ActionIcon variant="subtle" size="sm" aria-label="Close peek" onClick={() => s?.closePeek()}><CloseIcon size={20} /></ActionIcon>
        </Tooltip>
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
        <ActionIcon variant="subtle" size="sm" aria-label={floating ? "Dock" : "Float"} onClick={toggleFloat}>
          {floating ? <DockIcon size={20} /> : <FloatIcon size={20} />}
        </ActionIcon>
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
  // dockview calls onReady once and keeps its api through StrictMode's
  // fake unmount, so a remount attaches the api it kept again.
  const ready = useRef<DockviewApi | null>(null);
  const detach = useRef<(() => void) | null>(null);
  const onReady = useCallback((e: DockviewReadyEvent) => {
    ready.current = e.api;
    detach.current?.();
    detach.current = attach(e.api);
  }, [attach]);
  useEffect(() => {
    if (!detach.current && ready.current) detach.current = attach(ready.current);
    return () => { detach.current?.(); detach.current = null; };
  }, [attach]);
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
