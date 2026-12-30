import { Loader, Text } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import { useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import { useLocation, useNavigate } from "react-router";
import type { WorkUnit } from "../api/types";
import { ConversationActions } from "../conversation/ConversationHeader";
import { useDock } from "../dock/Dock";
import { panelId, type PanelProps } from "../dock/panels";
import { ConversationPane } from "../panes/ConversationPane";
import { Seen } from "../conversation/seen";
import { usePanelSeen } from "../dock/DockRoute";
import { InDock, useWork, WorkItemPane } from "../panes/WorkItemPane";
import { booksPath } from "../paths";
import { Problem } from "../Problem";
import { NotFound } from "../routes/NotFound";
import { workTabPath } from "./tree/api";
import { BooksSide, OPEN_SPEC, useTreeProjects } from "./tree/WorkTab";
import { WorkTree } from "./tree/WorkTree";
import "../panes/look.css";
import "./tree/tree.css";
import "./dock.css";

// The Work tab's panels in the dock (the architecture book's member-tabs.md,
// Panels): work-tree, the tree at the dock's left edge; work-item, the work
// item pane without its log; work-log and work-books, which follow the
// work-item panel; and item, the floating work item dialog, opened by ?item=
// on a Books route. On a narrow screen there's no dock, and WorkTab is the
// tab.

// Frame is a panel's box, in the panes' look.
function Frame({ children }: { children: ReactNode }) {
  return <div className="jam-look jam-pane work-tab work-dock" data-mantine-color-scheme="dark">{children}</div>;
}

// Empty is a follower with no leader open: what to open.
const Empty = ({ children }: { children: ReactNode }) => <Frame><p className="dim wt-empty">{children}</p></Frame>;

// useWorkItemKey is the key the work-item panel shows: the unit its
// followers show; undefined while it isn't open.
export function useWorkItemKey(): string | undefined {
  const { api } = useDock();
  const [key, setKey] = useState<string>();
  useEffect(() => {
    if (!api) return;
    let watching: { dispose(): void } | undefined;
    const watch = () => {
      watching?.dispose();
      const p = api.getPanel(panelId("work-item"));
      setKey((p?.params as { param?: string } | undefined)?.param);
      watching = p?.api.onDidParametersChange((ps) => setKey((ps as { param?: string }).param));
    };
    watch();
    // A move removes the panel and adds it back: look once it's settled.
    const later = (p: { id: string }) => { if (p.id === panelId("work-item")) queueMicrotask(watch); };
    const subs = [api.onDidAddPanel(later), api.onDidRemovePanel(later)];
    return () => {
      watching?.dispose();
      for (const s of subs) s.dispose();
    };
  }, [api]);
  return key;
}

// picked is the page the work item's list of changes picked last, for its
// unit, which the work-books panel shows; n counts the picks, so picking
// the same page again brings the pane back to it.
interface Picked { key: string; id: string; n: number }
let picked: Picked | undefined;
const pickers = new Set<() => void>();
const pickPage = (key: string, id: string) => {
  picked = { key, id, n: (picked?.n ?? 0) + 1 };
  for (const f of pickers) f();
};
const usePicked = () => useSyncExternalStore((f) => { pickers.add(f); return () => { pickers.delete(f); }; }, () => picked);

// WorkTreePanel is the work tree of the member's projects in scope, with the
// work-item panel's unit selected. A row opens its unit's route, and Create
// the new unit's.
export function WorkTreePanel() {
  const projects = useTreeProjects();
  const key = useWorkItemKey();
  const { search } = useLocation();
  const navigate = useNavigate();
  const client = useQueryClient();
  const onCreated = (u: WorkUnit) => {
    void client.invalidateQueries({ queryKey: ["work"] });
    void navigate(workTabPath(u.key));
  };
  return (
    <Frame>
      <div className="wt-col wt-list">
        <WorkTree projects={projects} selected={key} search={search} onCreated={onCreated} />
      </div>
    </Frame>
  );
}

// WorkItemPanel is the work item pane of the unit param names, without its
// work log, which the work-log panel shows. A page its list of changes
// picks shows in the work-books panel, which opens again if closed.
export function WorkItemPanel({ param }: PanelProps) {
  const dock = useDock();
  if (!param) return <Empty>Pick a work item from the list.</Empty>;
  const onPage = (id: string) => {
    pickPage(param, id);
    dock.open("work-books");
  };
  return <WorkItemPane key={param} unitKey={param} mode="pane" log={false} onPage={onPage} />;
}

// WorkLogPanel is the work log of the work-item panel's unit, under a
// header with the log's actions (Join, Leave, Call in).
export function WorkLogPanel() {
  const key = useWorkItemKey();
  if (!key) return <Empty>Open a work item to see its work log.</Empty>;
  return <WorkLog key={key} unitKey={key} />;
}

function WorkLog({ unitKey }: { unitKey: string }) {
  // Behind another tab, the log isn't seen: it doesn't mark itself read.
  const seen = usePanelSeen(panelId("work-log"));
  const q = useWork(unitKey);
  const here = useLocation();
  let body: ReactNode;
  if (q.isPending) body = <Loader m="md" size="sm" />;
  else if (!q.data) body = q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here.pathname + here.search} />;
  else if (!q.data.log) body = <Text c="dimmed" size="sm" p="md">No work log yet.</Text>;
  else {
    body = (
      <ConversationPane channel={q.data.log} frame={(c, log) => (
        <>
          <header className="topbar" style={{ height: 40 }}>
            <span className="title"><b>{unitKey}</b> work log</span>
            <ConversationActions c={c} />
          </header>
          {log}
        </>
      )} />
    );
  }
  return <Seen value={seen}><Frame><section className="wt-col wt-log" aria-label="Work log">{body}</section></Frame></Seen>;
}

// WorkBooksPanel is the books pane of the work-item panel's unit, at the
// page its list of changes picked last.
export function WorkBooksPanel() {
  const key = useWorkItemKey();
  const last = usePicked();
  if (!key) return <Empty>Open a work item to see its books.</Empty>;
  const p = last?.key === key ? last : undefined;
  return <Frame><BooksSide key={key} unitKey={key} page={p?.id} pick={p?.n ?? 0} docked /></Frame>;
}

// ItemPanel is the floating work item dialog of the unit param names, its
// work log included (member-tabs.md, "The floating work item dialog"): the
// dialog's Close and Escape close the panel, and ⧉ docks it as any group. A
// page its list of changes picks opens in the Books panel of the unit's
// project, in its spec's version while the spec is open.
export function ItemPanel({ param }: PanelProps) {
  const dock = useDock();
  const client = useQueryClient();
  const seen = usePanelSeen(panelId("item", param));
  if (!param) return null;
  const close = () => dock.api?.getPanel(panelId("item", param))?.api.close();
  const onPage = (id: string) => {
    const u = client.getQueryData<WorkUnit>(["work", param]);
    if (!u) return;
    const v = u.spec && OPEN_SPEC.has(u.spec.state) ? `?v=${encodeURIComponent(u.spec.id)}` : "";
    dock.open("books", u.project, { at: booksPath(u.project, "-", id) + v });
  };
  return (
    <InDock.Provider value>
      <Seen value={seen}>
        <WorkItemPane key={param} unitKey={param} mode="dialog" onClose={close} onPage={onPage} />
      </Seen>
    </InDock.Provider>
  );
}
