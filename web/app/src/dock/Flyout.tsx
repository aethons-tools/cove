import { ActionIcon, Loader, NavLink, Paper, Stack, Text, Tooltip } from "@mantine/core";
import { useQueryClient } from "@tanstack/react-query";
import type { DockviewApi } from "dockview-react";
import { useCallback, useEffect, useMemo, useRef, useState, type ComponentType, type KeyboardEvent as ReactKeyboardEvent, type PointerEvent as ReactPointerEvent } from "react";
import { useLocation } from "react-router";
import type { WorkUnit } from "../api/types";
import { useBooks } from "../books/api";
import { Problem } from "../Problem";
import { Rail } from "../rail/Rail";
import { Heading, List, needsYou } from "../rail/RailSections";
import { useRail } from "../rail/useRail";
import type { RailOpen } from "../rail/open";
import { NothingInScope } from "../scope/NothingInScope";
import { useScope } from "../scope/useScope";
import { useWorkNeedsYou } from "../work/tree/api";
import { useTreeProjects } from "../work/tree/WorkTab";
import { WorkTree } from "../work/tree/WorkTree";
import type { TabKind } from "./kinds";
import { BooksIcon, ConversationsIcon, WorkIcon, type IconProps } from "../icons";
import { useStage, type OpenOptions } from "./context";
import { clampFlyout, FLYOUT_MIN, FLYOUT_WIDTH, loadFlyoutWidth, saveFlyoutWidth } from "./layout";
import { PEEK } from "./open";
import "./dock.css";
import "../panes/look.css";
import "../work/dock.css";

// The flyout (the architecture book's stage page, The flyout): a strip at
// the stage's left edge with Books, Work, and Conversations, each of which
// opens the flyout over the stage at its list of what's in the scope. A
// click on the open list's button, or anywhere outside the flyout, closes
// it; what Mantine portals out of it (a select's list, the New item form)
// counts as inside. A click on a Work or Conversations row, or an agent's
// card, peeks at it, and the flyout stays open; a click on a book selects
// it; a double-click opens a tab and closes the flyout. Work carries an
// orange dot while a row of the work tree needs the viewer, Conversations
// while a Me row does. A narrow screen's drawer (shell/Drawer.tsx) shows the
// same lists, through FlyoutLists and useListDots. The flyout's right edge
// is a handle that resizes it (layout.ts saves its width); the drawer has
// none.

export type FlyoutList = "books" | "work" | "conversations";

// A peek opens GAP to the right of the flyout's width, so the list stays in
// view; STEP is an arrow key's change to the width. Z is above the stage,
// which keeps its floating groups (the peek) in a stacking context of its
// own (dock.css), and under Mantine's modals and popovers (200, 300), so
// what the lists portal out shows over it.
const GAP = 16;
const STEP = 16;
const Z = 150;

export const LISTS: { list: FlyoutList; label: string; icon: ComponentType<IconProps> }[] = [
  { list: "books", label: "Books", icon: BooksIcon },
  { list: "work", label: "Work", icon: WorkIcon },
  { list: "conversations", label: "Conversations", icon: ConversationsIcon },
];

// Opener is how a list opens things: peek at one, or open one in a tab,
// which closes the peek and the flyout. once, in the drawer, makes a single
// click on a book open it, as a double-click does, where the flyout's
// selects it.
export interface Opener {
  peek(kind: TabKind, param: string, opts?: OpenOptions): void;
  tab(kind: TabKind, param: string, opts?: OpenOptions): void;
  once?: boolean;
}

// useListDots is which lists carry the needs-you dot.
export function useListDots(projects: string[] | undefined): Partial<Record<FlyoutList, boolean>> {
  const { data: rail } = useRail();
  const { data: scope } = useScope();
  return {
    work: useWorkNeedsYou(projects ?? []),
    conversations: !!rail && needsYou(rail, scope),
  };
}

export function Flyout() {
  const [shown, setShown] = useState<FlyoutList | null>(null);
  const root = useRef<HTMLDivElement>(null);
  const stage = useStage();
  const projects = useTreeProjects();
  const dots = useListDots(projects);
  const [width, setWidth] = useState(FLYOUT_WIDTH);
  const widthRef = useRef(width);
  // endDrag stops the drag under way, if there is one, without saving.
  const endDrag = useRef<(() => void) | null>(null);

  // The flyout closing, or going, ends a drag of its handle.
  useEffect(() => () => endDrag.current?.(), [shown]);

  useEffect(() => {
    if (!shown) return;
    const onDown = (e: PointerEvent) => {
      const t = e.target;
      if (!(t instanceof Element) || root.current?.contains(t) || t.closest("[data-portal]")) return;
      setShown(null);
    };
    document.addEventListener("pointerdown", onDown, true);
    return () => document.removeEventListener("pointerdown", onDown, true);
  }, [shown]);

  const { open, closePeek, api } = stage;
  const opener = useMemo<Opener>(() => ({
    peek: (kind, param, opts) => open(kind, param, "peek", { ...opts, left: widthRef.current + GAP }),
    tab: (kind, param, opts) => {
      closePeek();
      open(kind, param, "tab", opts);
      setShown(null);
    },
  }), [open, closePeek]);

  // resize sets the width to next, clamped, and moves an open peek by as
  // much, so it follows the edge; save saves it too. A drag passes from, the
  // width and the peek's left edge when it started: the peek goes where it
  // was, moved by the width's change since, so a step that dockview stopped
  // at the stage's edge doesn't carry over to the next.
  const resize = (next: number, save = false, from?: { width: number; left?: number }) => {
    const w = clampFlyout(next);
    if (api && w !== widthRef.current) {
      const start = from ?? { width: widthRef.current, left: peekLeft(api) };
      if (start.left !== undefined) placePeek(api, start.left + w - start.width);
    }
    widthRef.current = w;
    setWidth(w);
    if (save) saveFlyoutWidth(w);
  };
  const onHandleDown = (e: ReactPointerEvent) => {
    if (e.button !== 0) return;
    e.preventDefault();
    endDrag.current?.();
    // The handle captures the pointer, so a release over a frame still ends
    // the drag.
    const handle = e.currentTarget, id = e.pointerId;
    handle.setPointerCapture?.(id);
    const x = e.clientX, from = { width: widthRef.current, left: api ? peekLeft(api) : undefined };
    const move = (m: PointerEvent) => resize(from.width + m.clientX - x, false, from);
    const stop = () => {
      document.removeEventListener("pointermove", move);
      document.removeEventListener("pointerup", up);
      document.removeEventListener("pointercancel", up);
      if (handle.hasPointerCapture?.(id)) handle.releasePointerCapture(id);
      endDrag.current = null;
    };
    const up = () => {
      stop();
      saveFlyoutWidth(widthRef.current);
    };
    endDrag.current = stop;
    document.addEventListener("pointermove", move);
    document.addEventListener("pointerup", up);
    document.addEventListener("pointercancel", up);
  };
  const onHandleKey = (e: ReactKeyboardEvent) => {
    const by = e.key === "ArrowLeft" ? -STEP : e.key === "ArrowRight" ? STEP : 0;
    if (!by) return;
    e.preventDefault();
    resize(widthRef.current + by, true);
  };
  // A list opened from closed takes the saved width.
  const toggle = (list: FlyoutList) => {
    if (!shown) {
      widthRef.current = loadFlyoutWidth();
      setWidth(widthRef.current);
    }
    setShown((s) => (s === list ? null : list));
  };

  // Escape in the flyout closes it, and not the peek too (the stage's
  // listener is on the document, under this one), unless what has the focus
  // took it: an open select's list, the lookup box's text.
  const onKeyDown = (e: ReactKeyboardEvent) => {
    const t = e.target;
    // A key from a dialog (the New item form, which closes itself), or from
    // what's portaled out of the flyout, isn't its.
    if (e.key !== "Escape" || !shown || e.defaultPrevented || !(t instanceof Element) || !root.current?.contains(t) || t.closest("[role=dialog]")) return;
    if (t instanceof HTMLElement && (t.getAttribute("aria-expanded") === "true" || (t instanceof HTMLInputElement && t.value))) return;
    e.preventDefault();
    setShown(null);
  };
  const title = LISTS.find((l) => l.list === shown)?.label;
  return (
    <div ref={root} className="jam-flyout" onKeyDown={onKeyDown} style={{ position: "relative", height: "100%", display: "flex" }}>
      <Stack gap={4} p={4} role="toolbar" aria-orientation="vertical" aria-label="Lists"
        style={{ borderRight: "1px solid var(--mantine-color-default-border)" }}>
        {LISTS.map(({ list, label, icon: Icon }) => (
          <Tooltip key={list} label={label} position="right">
            <ActionIcon size="lg" variant={shown === list ? "light" : "subtle"} color="gray" aria-label={label}
              aria-pressed={shown === list} onClick={() => toggle(list)}
              style={{ position: "relative", overflow: "visible" }}>
              <Icon size={20} />
              {dots[list] && (
                <span role="img" aria-label="Needs you" title="Needs you"
                  style={{ position: "absolute", top: 2, right: 2, width: 8, height: 8, borderRadius: 4, background: "var(--st-waiting)" }} />
              )}
            </ActionIcon>
          </Tooltip>
        ))}
      </Stack>
      {shown && (
        <Paper component="section" aria-label={title} shadow="md" withBorder radius={0}
          style={{ position: "absolute", left: "100%", top: 0, bottom: 0, width, zIndex: Z, display: "flex", flexDirection: "column", minHeight: 0 }}>
          <div style={{ flex: 1, minHeight: 0, overflowY: "auto", display: "flex", flexDirection: "column" }}>
            <FlyoutLists list={shown} projects={projects} opener={opener} />
          </div>
          <div className="jam-flyout-handle" role="separator" aria-orientation="vertical" aria-label="Resize the list" tabIndex={0}
            aria-valuenow={width} aria-valuemin={FLYOUT_MIN} aria-valuemax={clampFlyout(Infinity)}
            onPointerDown={onHandleDown} onDoubleClick={() => resize(FLYOUT_WIDTH, true)} onKeyDown={onHandleKey} />
        </Paper>
      )}
    </div>
  );
}

// peekWindow is the peek's floating window, when it's open. dockview's API
// has no call that moves a floating group in place, so it reaches the
// component's floating window.
function peekWindow(api: DockviewApi) {
  const group = api.getPanel(PEEK)?.group;
  if (!group) return undefined;
  const { component } = api as unknown as { component?: { getFloatingWindowForGroup?(g: unknown): { overlay: { toJSON(): { left?: number } }; position(b: { left: number }): void } | undefined } };
  return component?.getFloatingWindowForGroup?.(group);
}

// peekLeft is the peek's left edge, when it's open with its left edge
// anchored.
function peekLeft(api: DockviewApi): number | undefined {
  const left = peekWindow(api)?.overlay.toJSON().left;
  return typeof left === "number" ? left : undefined;
}

// placePeek moves the peek's left edge to left, or to 0 from left of it.
function placePeek(api: DockviewApi, left: number) {
  peekWindow(api)?.position({ left: Math.max(0, left) });
}

// FlyoutLists is the list named, opening things with opener. With follow
// (the drawer), the conversations' rows and cards follow their own links,
// which name a conversation or a session by its short id and mark the one
// open; the narrow shell's RailSignals chimes.
export function FlyoutLists({ list, projects, opener, follow = false }: { list: FlyoutList; projects?: string[]; opener: Opener; follow?: boolean }) {
  if (list === "books") return <BooksList projects={projects} opener={opener} />;
  if (list === "work") return <WorkList projects={projects} opener={opener} />;
  if (follow) return <Rail drawer />;
  return <ConversationsList opener={opener} />;
}

// BooksList is the books of each of the member's projects in scope, grouped
// by project. A click (or Space) selects a book, or opens it with
// opener.once; a double-click, or Enter, opens it in a tab.
function BooksList({ projects, opener }: { projects?: string[]; opener: Opener }) {
  const [picked, setPicked] = useState<string>();
  if (!projects) return <Loader m="md" size="sm" />;
  if (projects.length === 0) return <NothingInScope />;
  return (
    <Stack gap="xs" p="xs">
      {projects.map((p) => <ProjectBooks key={p} project={p} picked={picked} pick={setPicked} opener={opener} />)}
    </Stack>
  );
}

function ProjectBooks({ project, picked, pick, opener }: { project: string; picked?: string; pick: (id: string) => void; opener: Opener }) {
  const q = useBooks(project);
  const here = useLocation();
  // A project with no books (or none on the block model) says so.
  const none = <Text c="dimmed" size="sm" px="sm">No books.</Text>;
  let body;
  if (q.isPending) body = <Loader m="sm" size="xs" />;
  else if (!q.data) body = q.error?.status === 404 ? none : <Problem error={q.error!} here={here.pathname + here.search} />;
  else if (q.data.books.length === 0) body = none;
  else {
    body = (
      <List label={`${project} books`}>
        {q.data.books.map((b) => {
          const id = `${project}/${b.folder}`;
          return (
            <li key={b.folder}>
              <NavLink component="button" py={4} label={b.title || b.name || b.folder} active={picked === id}
                onClick={() => (opener.once ? opener.tab("book", id) : pick(id))} onDoubleClick={() => opener.tab("book", id)}
                onKeyDown={(e) => { if (e.key === "Enter") { e.preventDefault(); opener.tab("book", id); } }} />
            </li>
          );
        })}
      </List>
    );
  }
  return (
    <section aria-label={project}>
      <Heading>{project}</Heading>
      {body}
    </section>
  );
}

// WorkList is the work tree, in the panes' look: a click on a row peeks at
// its unit, a double-click opens it in a tab, and Create opens the new unit
// in a tab.
function WorkList({ projects, opener }: { projects?: string[]; opener: Opener }) {
  const client = useQueryClient();
  const onCreated = useCallback((u: WorkUnit) => {
    void client.invalidateQueries({ queryKey: ["work"] });
    opener.tab("work", u.key);
  }, [client, opener]);
  return (
    <div className="jam-look jam-pane work-tab work-dock" style={{ flex: 1, minHeight: 0 }}>
      <div className="wt-col wt-list">
        <WorkTree projects={projects} onOpen={(key, how) => opener[how]("work", key)} onCreated={onCreated} />
      </div>
    </div>
  );
}

// ConversationsList is the rail's Me and Agents and its looking up, without
// work logs: a click on a row or a card peeks at it, a double-click opens
// it in a tab.
function ConversationsList({ opener }: { opener: Opener }) {
  const open = useMemo<RailOpen>(() => ({
    conversation: (id, session) => opener.peek("conversation", id, { session }),
    session: (id) => opener.peek("session", id),
    twice: {
      conversation: (id, session) => opener.tab("conversation", id, { session }),
      session: (id) => opener.tab("session", id),
    },
  }), [opener]);
  return <Rail open={open} />;
}
