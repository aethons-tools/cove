import { Loader, MantineThemeProvider, Menu, Text } from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { notifications } from "@mantine/notifications";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { createContext, useContext, useEffect, useMemo, useState, type ReactNode } from "react";
import { Link, useLocation } from "react-router";
import { apiGet, apiPost, POLL_MS, type ApiError } from "../api/client";
import type { Conversation, WorkMove, WorkUnit } from "../api/types";
import { ConversationActions } from "../conversation/ConversationHeader";
import { useConversation } from "../conversation/useConversation";
import { FloatWindow } from "../FloatWindow";
import { workPath } from "../paths";
import { Problem } from "../Problem";
import { useRail } from "../rail/useRail";
import { NotFound } from "../routes/NotFound";
import { EditItem } from "../work/EditItem";
import { ItemPanel, StatusChip, WorkPanel } from "../work/WorkPanel";
import { ConversationPane } from "./ConversationPane";
import { statusColor } from "./look";
import { Split } from "./Split";
import "./look.css";
import { DropdownIcon } from "../icons";

// useWork is GET api/work/{key}: the unit of work's record.
export const useWork = (key: string) => useQuery<WorkUnit, ApiError>({
  queryKey: ["work", key],
  queryFn: () => apiGet<WorkUnit>(`work/${encodeURIComponent(key)}`),
  refetchInterval: POLL_MS,
});

// InDock is set by the stage's floating work item (the stage page, The
// floating work item): the dialog is then its floating group's, with no
// window of its own, and Escape closes it only from inside it.
export const InDock = createContext(false);

// WorkItemPane is a unit of work (the architecture book's stage page, "The shared panes";
// work-units.md, "The work item pane"): its header, then the item, with its
// spec's list of changes calling onPage, its agents and its pull requests,
// over a ConversationPane of its work log (with no log yet, a note saying
// so), with a bar between them the person drags; log false leaves the work
// log out (a stage work tab's log part shows it), its actions kept in the
// header. In mode "dialog" it is the
// status view's floating window (on the stage, its floating group), with Open in Work
// and Close (onClose; so does Escape); given onOpen, Open in tab calls it in
// place of Open in Work (the stage's floating work item). A unit the viewer
// may not read is not found.
//
// unitKey is the pane's key: React keeps the prop name key for itself.
export function WorkItemPane({ unitKey, mode, onPage, onClose, onOpen, log = true }: {
  unitKey: string; mode: "pane" | "dialog"; onPage?: (pageID: string) => void; onClose?: () => void; onOpen?: () => void; log?: boolean;
}) {
  const q = useWork(unitKey);
  const rail = useRail();
  const here = useLocation();
  const client = useQueryClient();
  const [editing, edit] = useDisclosure(false);
  const dialog = mode === "dialog";
  const portal = usePanePortal();
  const docked = useContext(InDock) && dialog;
  // Escape closes the dialog, but not while the Edit form, its own
  // dialog, is open, nor when it dismisses a menu or a select's list; in
  // the dock, only from inside the panel. It takes the key, so a stage
  // around it doesn't close its peek too: from inside, the dialog hears it
  // (onKeyDown) before any listener on the document.
  const onKeyDown = (e: { nativeEvent: KeyboardEvent }) => {
    if (!onClose || !escCloses(e.nativeEvent, editing)) return;
    e.nativeEvent.preventDefault();
    onClose();
  };
  useEffect(() => {
    if (!dialog || docked || !onClose) return;
    const esc = (e: KeyboardEvent) => {
      if (!escCloses(e, editing)) return;
      e.preventDefault();
      onClose();
    };
    document.addEventListener("keydown", esc);
    return () => document.removeEventListener("keydown", esc);
  }, [dialog, docked, onClose, editing]);
  // took is a write's answer: the unit as it left it.
  const took = (u: WorkUnit) => client.setQueryData(["work", unitKey], u);

  let body: ReactNode;
  if (q.isPending) body = <Loader m="md" size="sm" />;
  else if (!q.data) body = q.error?.status === 404 ? <NotFound /> : <Problem error={q.error!} here={here.pathname + here.search} />;
  else {
    const u = q.data;
    // The current worker's status is the rail's (a unit's record has none).
    const row = rail.data?.work.find((w) => w.key === u.key);
    const item = (
      <section className="item" aria-label="Item" style={log ? undefined : { flex: 1, minHeight: 0 }}>
        <ItemPanel unit={u} onPage={onPage} />
        <WorkPanel unit={u} status={row?.worker} />
      </section>
    );
    // layout is the pane around the log, under a header with c's actions.
    const layout = (log: ReactNode, c?: Conversation) => (
      <>
        <WorkHeader u={u} c={c} took={took} edit={edit.open} />
        <Split name={dialog ? "work-item-dialog" : "work-item"} label="the item" first={item}
          second={<section aria-label="Work log" style={{ display: "flex", flexDirection: "column", flex: 1, minHeight: 0 }}>{log}</section>} />
        {u.own && <EditItem unit={u} project={u.project} opened={editing} onClose={edit.close} onSaved={took} />}
      </>
    );
    // A unit has no work log until something posts to it (a new item has none).
    if (!log) {
      body = (
        <>
          {u.log ? <LogHeader u={u} took={took} edit={edit.open} /> : <WorkHeader u={u} took={took} edit={edit.open} />}
          {item}
          {u.own && <EditItem unit={u} project={u.project} opened={editing} onClose={edit.close} onSaved={took} />}
        </>
      );
    } else {
      body = u.log
        ? <ConversationPane channel={u.log} frame={(c, l) => layout(l, c)} />
        : layout(<Text c="dimmed" size="sm" p="md">No work log yet.</Text>);
    }
  }

  // What the pane portals out of it (a menu, the Edit form) takes its look.
  body = <MantineThemeProvider theme={portal}>{body}</MantineThemeProvider>;
  const openInWork = onOpen
    ? <button type="button" className="btn" onClick={onOpen} title="Open it in a tab">Open in tab</button>
    : <Link to={workPath(unitKey)} title="Open it in the Work tab" style={{ fontSize: 12 }}>Open in Work</Link>;
  if (!dialog) return <div className="jam-look jam-pane work-pane" data-mantine-color-scheme="dark">{body}</div>;
  // In the dock, the panel is the window: the dialog's bar heads it.
  if (docked) {
    return (
      <div tabIndex={-1} onKeyDown={onKeyDown} className="jam-look jam-pane work-pane" data-mantine-color-scheme="dark" role="dialog" aria-label={unitKey}>
        <div className="topbar" style={{ height: 36 }}>
          <b>{unitKey}</b>{openInWork}
          <span style={{ flex: 1 }} />
          <button type="button" className="btn" onClick={() => onClose?.()}>Close</button>
        </div>
        {body}
      </div>
    );
  }
  // The dialog's root takes the look without a box of its own, so its
  // window floats over the view as the status view's do.
  return (
    <div className="jam-look jam-pane" data-mantine-color-scheme="dark" style={{ display: "contents" }} onKeyDown={onKeyDown}>
      <FloatWindow className="item-win" at={dialogAt()} onClose={() => onClose?.()}
        title={<><span>{unitKey}</span>{openInWork}</>}>
        {body}
      </FloatWindow>
    </div>
  );
}

// escCloses is whether e closes a dialog: an Escape nothing took, not
// while editing nor in a dropdown.
const escCloses = (e: KeyboardEvent, editing: boolean) =>
  e.key === "Escape" && !editing && !e.defaultPrevented && !inDropdown(e.target);

// inDropdown is whether t is in a menu or a Mantine dropdown, or is the
// target of an open one (a select's input), whose Escape closes only it. A
// disclosure toggle, expanded but with no popup, is not.
export const inDropdown = (t: EventTarget | null) => t instanceof Element &&
  t.closest('[role="menu"], [role="listbox"], .mantine-Popover-dropdown, [aria-haspopup]:not([aria-haspopup="false"])[aria-expanded="true"], [role="combobox"][aria-expanded="true"]') !== null;

// usePanePortal is a theme whose portals render into a node of the pane's
// own, in the body, with its look and Mantine's dark scheme: portaled out
// of the pane, a menu or a modal would otherwise take the page's scheme.
function usePanePortal() {
  const [node] = useState(() => {
    const n = document.createElement("div");
    n.className = "jam-look jam-pane";
    n.setAttribute("data-mantine-color-scheme", "dark");
    return n;
  });
  useEffect(() => {
    document.body.appendChild(node);
    return () => node.remove();
  }, [node]);
  return useMemo(() => ({ components: { Portal: { defaultProps: { target: node } } } }), [node]);
}

// dialogAt is where the dialog opens: near the view's right edge.
const dialogAt = () => ({ x: Math.max(16, window.innerWidth - 560 - 48), y: 96 });

// UNIT_STATUSES are the statuses a unit of Jam's own moves to: keep them
// in step with jam.UnitStatuses (internal/jam/units.go).
const UNIT_STATUSES = ["backlog", "todo", "in-progress", "in-review", "needs-input", "blocked", "done", "canceled"];

// waits is whether a blocker of u is still open.
const waits = (u: WorkUnit) => u.blockers.some((b) => b.status !== "done" && b.status !== "canceled");

// WorkHeader is the pane's header, a top bar as the status view's: the
// unit's key and title (linked to its issue, for a unit its tracker backs);
// its status in its status's color, for a unit of Jam's own as a menu that
// moves it (item_move); its state; Edit, for a unit of Jam's own; and the
// actions of its log c, when it has one (Join, Leave, Call in). took has
// a write's answer.
function WorkHeader({ u, c, took, edit }: { u: WorkUnit; c?: Conversation; took: (u: WorkUnit) => void; edit: () => void }) {
  const issue = (text: string) => (u.url
    ? <a href={u.url} target="_blank" rel="noreferrer" title="Open the issue on the tracker">{text}</a>
    : text);
  const color = statusColor(u.status, u.lane, waits(u));
  return (
    <header className="topbar" aria-label="Unit of work" style={{ height: "auto", minHeight: 52, flexWrap: "wrap", paddingBlock: 6 }}>
      <h2 className="title" style={{ margin: 0, fontSize: 15, fontWeight: 400 }}>
        <b>{issue(u.key)}</b>{u.title && <> {issue(u.title)}</>}
      </h2>
      {u.own
        ? <StatusMenu u={u} color={color} took={took} />
        : <StatusChip status={u.status} lane={u.lane} waits={waits(u)} />}
      {u.state && <span className="chip" title="Its reported state">{u.state.replace("-", " ")}</span>}
      {u.own && <button type="button" className="btn" onClick={edit}>Edit</button>}
      {c && <ConversationActions c={c} />}
    </header>
  );
}

// LogHeader is the header of a pane that leaves its work log out, with the
// actions of the log all the same.
function LogHeader({ u, took, edit }: { u: WorkUnit; took: (u: WorkUnit) => void; edit: () => void }) {
  const c = useConversation(u.log).data?.pages[0];
  return <WorkHeader u={u} c={c} took={took} edit={edit} />;
}

// StatusMenu is a unit's status as a menu: picking another moves it there.
function StatusMenu({ u, color, took }: { u: WorkUnit; color: string; took: (u: WorkUnit) => void }) {
  const [busy, setBusy] = useState(false);
  const move = async (status: string) => {
    if (status === u.status) return;
    setBusy(true);
    try {
      const req: WorkMove = { status };
      took(await apiPost<WorkUnit>(`work/${encodeURIComponent(u.key)}/status`, req));
    } catch (e) {
      notifications.show({ color: "red", message: (e as ApiError).message });
    } finally {
      setBusy(false);
    }
  };
  return (
    <Menu position="bottom-end" withinPortal>
      <Menu.Target>
        <button type="button" className="btn" disabled={busy} aria-busy={busy} aria-label={`Status: ${u.status.replace("-", " ")}`}
          style={{ display: "inline-flex", alignItems: "center", gap: 6, boxShadow: `inset 0 0 0 1px ${color}` }}>
          <span className="dot" style={{ background: color }} aria-hidden />{u.status.replace("-", " ")} <DropdownIcon />
        </button>
      </Menu.Target>
      <Menu.Dropdown aria-label="Move to">
        {UNIT_STATUSES.map((st) => (
          <Menu.Item key={st} onClick={() => void move(st)} disabled={st === u.status}
            leftSection={<span style={{ width: 10, height: 10, borderRadius: "50%", display: "inline-block", background: statusColor(st, u.lane) }} aria-hidden />}>{st.replace("-", " ")}</Menu.Item>
        ))}
      </Menu.Dropdown>
    </Menu>
  );
}
