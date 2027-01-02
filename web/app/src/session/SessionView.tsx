import { ActionIcon, Button, Group, Text, Tooltip } from "@mantine/core";
import { useRef, type CSSProperties, type KeyboardEvent, type PointerEvent, type ReactNode } from "react";
import { SessionHeader } from "./SessionHeader";
import { useSessionHead } from "./useSession";
import { usePaneLayout } from "./usePaneLayout";
import { clampSize, KEY_STEP, MIN_MAIN, MIN_PANE, TAB_LABEL, type PaneTab } from "./layout";
import { PaneBody } from "./PaneTabs";
import { CloseIcon } from "../icons";

const GROW: Record<string, number> = { ArrowLeft: 1, ArrowUp: 1, ArrowRight: -1, ArrowDown: -1 };
const border = "1px solid var(--mantine-color-default-border)";

// useLiveHead is session id's header while it lives: undefined without a
// session, before it loads, and once it's gone. A failed refetch keeps the
// last data; a 404 means the session is gone.
export function useLiveHead(id: string | null) {
  const q = useSessionHead(id);
  return id && q.error?.code !== "not_found" ? q.data : undefined;
}

// PaneBox is one tab of the session pane, scrolled: the narrow layout's
// pane and the stage's session parts draw it. id names it for the header's tabs (aria-controls).
export function PaneBox({ sid, tab, busy, ended, onAsk, id }: {
  sid: string; tab: PaneTab; busy: boolean; ended?: boolean; onAsk: (id: string) => void; id?: string;
}) {
  // Thinking scrolls its own list.
  return (
    <div id={id} role="tabpanel" aria-label={TAB_LABEL[tab]}
      style={tab === "thinking" ? { flex: 1, minHeight: 0, overflow: "hidden" } : { flex: 1, minHeight: 0, overflow: "auto", padding: "8px 12px 14px" }}>
      <PaneBody id={sid} tab={tab} busy={busy} ended={ended} onAsk={onAsk} />
    </div>
  );
}

// EndedBar takes an ended session's header's place in its own view: its
// Timeline button, the one panel that still shows the session.
// controls is the pane's id, where it has one (not on the stage).
export function EndedBar({ tab, onTab, controls }: { tab: PaneTab | null; onTab: (t: PaneTab) => void; controls?: string }) {
  return (
    <Group component="section" aria-label="Ended session" gap="xs" px="sm" py={6} style={{ borderBottom: border }}>
      <Button size="compact-xs" ml="auto" variant={tab === "timeline" ? "light" : "subtle"} aria-pressed={tab === "timeline"}
        aria-controls={controls} onClick={() => onTab("timeline")}>{TAB_LABEL.timeline}</Button>
    </Group>
  );
}

// SessionView is the layout without the stage (a narrow window): it
// lays out a conversation, or a session's own view (header null): when it is a session's home (id), the session's header (its name
// links to the session view from a conversation), then the conversation
// (header, then messages) beside or above the session pane. Without a session, or once it's gone
// (its head 404s), it is the plain conversation; a session's own view then
// keeps the Timeline panel, with EndedBar in place of the header. Its shape never changes
// with id, so the conversation (composer, reading place) stays mounted
// when a session ends or appears.
export function SessionView({ id, linked, onAsk, header, children }: {
  id: string | null; linked: string | null; onAsk: (id: string) => void; header: ReactNode; children: ReactNode;
}) {
  const h = useLiveHead(id);
  const gone = useSessionHead(id).error?.code === "not_found";
  const ended = !!id && header == null && gone;
  const pane = usePaneLayout(id ?? "", { linked });
  const split = useRef<HTMLDivElement>(null);
  const right = pane.place === "right";
  const tab = h ? pane.tab : ended && pane.tab === "timeline" ? "timeline" : null;
  const total = () => {
    const r = split.current!.getBoundingClientRect();
    return right ? r.width : r.height;
  };
  const onKey = (e: KeyboardEvent) => {
    const grow = GROW[e.key];
    if (!grow) return;
    e.preventDefault();
    pane.resize(clampSize(pane.size + grow * KEY_STEP, total()), true);
  };
  const onDown = (e: PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.preventDefault();
    const div = e.currentTarget;
    div.setPointerCapture(e.pointerId);
    const move = (ev: globalThis.PointerEvent) => {
      const r = split.current!.getBoundingClientRect();
      pane.resize(clampSize(right ? r.right - ev.clientX : r.bottom - ev.clientY, right ? r.width : r.height));
    };
    const up = () => {
      div.removeEventListener("pointermove", move);
      div.removeEventListener("pointerup", up);
      div.removeEventListener("pointercancel", up);
      pane.commit();
    };
    div.addEventListener("pointermove", move);
    div.addEventListener("pointerup", up);
    div.addEventListener("pointercancel", up);
  };
  // The size is clamped in CSS too, so a window smaller than when it was
  // saved still leaves the messages room.
  const paneStyle: CSSProperties = right
    ? { flex: `0 0 ${pane.size}px`, minWidth: MIN_PANE, maxWidth: `calc(100% - ${MIN_MAIN}px)`, minHeight: 0 }
    : { flex: `0 0 ${pane.size}px`, minHeight: MIN_PANE, maxHeight: `calc(100% - ${MIN_MAIN}px)` };
  return (
    <>
      {h && <SessionHeader key={h.id} head={h} tab={tab} onTab={pane.toggle} linked={header != null} />}
      {ended && <EndedBar tab={tab} onTab={pane.toggle} controls="session-pane-body" />}
      {header}
      <div ref={split} data-place={pane.place} style={{ flex: 1, minHeight: 0, display: "flex", flexDirection: right ? "row" : "column" }}>
        <div style={{ flex: 1, minWidth: 0, minHeight: 0, display: "flex", flexDirection: "column" }}>{children}</div>
        {tab && (
          <>
            <div role="separator" tabIndex={0} aria-label="Resize the session pane" aria-orientation={right ? "vertical" : "horizontal"}
              onKeyDown={onKey} onPointerDown={onDown}
              style={{ flex: "0 0 5px", cursor: right ? "col-resize" : "row-resize", background: "var(--mantine-color-default-border)", touchAction: "none" }} />
            <aside aria-label="Session pane" style={{ ...paneStyle, display: "flex", flexDirection: "column", overflow: "hidden" }}>
              <Group gap={6} px="sm" py={6} style={{ borderBottom: border }}>
                <Text fw={700} size="sm">{TAB_LABEL[tab]}</Text>
                <span style={{ flex: 1 }} />
                {!pane.narrow && <ActionIcon variant="subtle" size="sm" title="Move the pane right or below" aria-label="Move the pane right or below" onClick={pane.flip}>⇄</ActionIcon>}
                <Tooltip label="Close the pane"><ActionIcon variant="subtle" size="sm" aria-label="Close the pane" onClick={pane.close}><CloseIcon size={20} /></ActionIcon></Tooltip>
              </Group>
              <PaneBox id="session-pane-body" sid={id!} tab={tab} busy={h?.state.class === "busy"} ended={!h} onAsk={onAsk} />
            </aside>
          </>
        )}
      </div>
    </>
  );
}
