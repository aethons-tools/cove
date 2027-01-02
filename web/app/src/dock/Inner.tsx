import "dockview-react/dist/styles/dockview.css";
import "./dock.css";
import { ActionIcon, Menu } from "@mantine/core";
import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type FunctionComponent } from "react";
import { DockviewReact, type DockviewApi, type DockviewReadyEvent, type IDockviewHeaderActionsProps, type IDockviewPanelProps, type SerializedDockview } from "dockview-react";
import { arrange, KIND_DEFS, knownLater, PART_DEFS, partParams, PARTS, partsOfKind, tabId, type Part, type TabKind } from "./kinds";
import { floatAt, kindSaver, loadKind, peekSaver, restoreFrom } from "./layout";

// A stage tab's inner dock (the architecture book's stage page, The stage and
// Tab kinds): a second DockviewReact of the tab's parts, with no floating or
// popout groups. Its drags carry its own dock's id, and it takes none from
// another dock (no onUnhandledDragOverEvent), so a part never leaves its
// tab. A tab lays out its kind's saved arrangement, else the default, and
// saves its own (one saved before the kind gained parts, whose parts' params
// don't name them, takes them in their default places); a peek lays out the
// arrangement saved for its thing, without the parts its peek doesn't show,
// else its peek's parts, and saves its own for its thing (layout.ts,
// jam-floats), taking the parts its peek shows that it predates the same way. With every part closed, an empty group keeps its + to open
// one again.

export interface InnerProps {
  kind: TabKind;
  param: string;
  // peek makes the inner dock a peek's, of its peek's parts.
  peek?: boolean;
  // onReady hands over the inner dock's api (tests, and the stage to bring a
  // part forward).
  onReady?(api: DockviewApi): void;
}

const theme = { name: "jam", className: "dockview-theme-jam" };

export function Inner({ kind, param, peek = false, onReady }: InnerProps) {
  // dropped is the parts a part took out of the tab's (useDropPart).
  const [dropped, setDropped] = useState<Part[]>([]);
  const parts = useMemo(() => partsOfKind(kind, peek).filter((p) => !dropped.includes(p)), [kind, peek, dropped]);
  const drop = useCallback((p: Part) => setDropped((d) => (d.includes(p) ? d : [...d, p])), []);
  const inner = useMemo(() => ({ kind, param, peek, parts, drop }), [kind, param, peek, parts, drop]);
  const detach = useRef<(() => void) | null>(null);
  const ready = useCallback((e: DockviewReadyEvent) => {
    detach.current?.();
    const { api } = e;
    if (peek) {
      // A peek takes its thing's arrangement, without the parts its peek
      // doesn't show; with none of them left, its peek's parts.
      const saved = floatAt(tabId(kind, param))?.layout ?? null;
      const own = Object.keys(saved?.panels ?? {}).some((id) => (parts as string[]).includes(id));
      if (restoreFrom(api, own ? saved : null, (a) => arrange(a, kind, parts))) {
        for (const p of api.panels.filter((p) => !(parts as string[]).includes(p.id))) p.api.close();
        if (own) takeLater(api, kind, saved, parts);
      }
    } else {
      // A tab takes the kind's arrangement, only one with parts, all of
      // them the kind's.
      const saved = loadKind(kind);
      const ids = Object.keys(saved?.panels ?? {});
      const fits = ids.length > 0 && ids.every((id) => (parts as string[]).includes(id));
      if (restoreFrom(api, fits ? saved : null, (a) => arrange(a, kind))) takeLater(api, kind, saved);
    }
    const save = peek ? peekSaver(tabId(kind, param), () => api.toJSON()) : kindSaver(kind, () => api.toJSON());
    const sub = api.onDidLayoutChange(() => save.schedule());
    detach.current = () => { sub.dispose(); save.flush(); };
    onReady?.(api);
    // The kind, its parts, and peek are the tab's for its life: a tab shows
    // another thing as a new panel (open.ts).
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useEffect(() => () => { detach.current?.(); detach.current = null; }, []);

  return (
    <InnerContext.Provider value={inner}>
      <DockviewReact
        className="jam-dock jam-inner"
        theme={theme}
        components={components}
        onReady={ready}
        disableFloatingGroups
        noPanelsOverlay="emptyGroup"
        rightHeaderActionsComponent={PartMenu}
      />
    </InnerContext.Provider>
  );
}

// takeLater gives an arrangement saved before kind gained parts, and laid
// out in api, those parts in their default places, only the ones in only (a
// peek's) when it's given; its parts then know them, so closing them sticks.
function takeLater(api: DockviewApi, kind: TabKind, saved: SerializedDockview | null, only?: Part[]): void {
  const known = knownLater(saved?.panels ?? {});
  const unknown = (KIND_DEFS[kind].later ?? []).filter((p) => !known.has(p));
  if (!unknown.length) return;
  for (const p of api.panels) p.api.updateParameters(partParams(kind));
  arrange(api, kind, unknown.filter((p) => !api.getPanel(p) && (!only || only.includes(p))));
}

// InnerContext is the inner dock's tab, which its parts and its headers'
// menus read (dockview draws them under the DockviewReact).
interface InnerValue { kind: TabKind; param: string; peek: boolean; parts: Part[]; drop(p: Part): void }
const InnerContext = createContext<InnerValue | null>(null);

// useDropPart takes a part out of its tab's for the tab's life: + no
// longer offers it (a peek's log, for a unit with no work log). It doesn't
// close the part.
export function useDropPart(): (p: Part) => void {
  return useContext(InnerContext)?.drop ?? noDrop;
}

const noDrop = () => {};

// components are dockview's, one per part: the part's component with its
// tab's kind and param, and its inner dock.
const components: Record<string, FunctionComponent<IDockviewPanelProps>> = Object.fromEntries(PARTS.map((p) => {
  const C = PART_DEFS[p].component;
  const Part = ({ containerApi }: IDockviewPanelProps) => {
    const t = useContext(InnerContext);
    return t ? <C kind={t.kind} param={t.param} peek={t.peek} dock={containerApi} /> : null;
  };
  Part.displayName = `Part(${p})`;
  return [p, Part];
}));

// PartMenu is an inner group header's +: the tab's parts that aren't open,
// one of which opens in this group. It's worked out as it opens: dockview
// redraws a header only when its own group changes.
function PartMenu({ group, containerApi }: IDockviewHeaderActionsProps) {
  const t = useContext(InnerContext);
  const parts = t?.parts ?? [];
  return (
    <div className="jam-dock-actions">
      <Menu position="bottom-end" withinPortal>
        <Menu.Target>
          <ActionIcon variant="subtle" size="xs" aria-label="Open a part">+</ActionIcon>
        </Menu.Target>
        <Menu.Dropdown>
          <ClosedParts parts={parts} open={(p) => containerApi.addPanel({ id: p, component: p, title: PART_DEFS[p].title, params: t ? partParams(t.kind) : {}, position: { referenceGroup: group } })} has={(p) => !!containerApi.getPanel(p)} />
        </Menu.Dropdown>
      </Menu>
    </div>
  );
}

function ClosedParts({ parts, open, has }: { parts: Part[]; open(p: Part): void; has(p: Part): boolean }) {
  const closed = parts.filter((p) => !has(p));
  if (closed.length === 0) return <Menu.Label>Every part is open</Menu.Label>;
  return closed.map((p) => <Menu.Item key={p} onClick={() => open(p)}>{PART_DEFS[p].title}</Menu.Item>);
}
