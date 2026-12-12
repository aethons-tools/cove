import { useCallback } from "react";
import type { AgentItem, StatusBoard } from "../api/types";
import { FrameView } from "../session/frames/FrameView";
import { usePaneTab } from "../session/useSession";

// Point is what a person points at on the board: a jam-point message's
// point (metafore/books/architecture/manual-specboard.md § In the status page).
export type Point = { request: string; page: string; lines?: [number, number]; slot?: string; text?: string };

const str = (x: unknown): x is string => typeof x === "string" && x !== "";
const line = (x: unknown): x is number => Number.isInteger(x) && (x as number) > 0;

// pointOf is a jam-point message's point, or null for any other message.
export function pointOf(data: unknown): Point | null {
  const d = data as { type?: unknown; point?: Record<string, unknown> } | null;
  if (!d || typeof d !== "object" || d.type !== "jam-point" || !d.point || typeof d.point !== "object") return null;
  const { request, page, lines, slot, text } = d.point;
  if (!str(request) || !str(page)) return null;
  const p: Point = { request, page };
  if (Array.isArray(lines) && lines.length === 2 && line(lines[0]) && line(lines[1])) p.lines = [lines[0], lines[1]];
  if (p.lines && str(slot)) p.slot = slot;
  if (p.lines && typeof text === "string") p.text = text.replace(/\s+/g, " ").trim().slice(0, 80);
  return p;
}

// pointLabel is a point as the chats' Pointing at line names it:
// `<request> <page>:<first>-<last>[, slot <slot>] "<text>"`, or
// `<request> <page>` for a page alone.
export function pointLabel(p: Point): string {
  if (!p.lines) return `${p.request} ${p.page}`;
  return `${p.request} ${p.page}:${p.lines[0]}-${p.lines[1]}${p.slot ? `, slot ${p.slot}` : ""}${p.text ? ` "${p.text}"` : ""}`;
}

const originOf = (u: string) => {
  try { return new URL(u).origin; } catch { return ""; }
};

// BoardView is the status view's Board: the spec board, framed from the
// preview its session exposes as specboard, as the session view's View here
// frames a preview. It takes a jam-point only from the board's frame and the
// preview's origin.
export function BoardView({ board, agent, onPoint }: { board?: StatusBoard; agent?: AgentItem; onPoint: (p: Point) => void }) {
  const origin = board ? originOf(board.preview) : "";
  const heard = useCallback((e: MessageEvent) => {
    if (!origin || e.origin !== origin) return;
    const p = pointOf(e.data);
    if (p) onPoint(p);
  }, [origin, onPoint]);
  if (!board) return <NoBoard agent={agent} />;
  return (
    <div className="board">
      <FrameView key={`${board.session} ${board.preview}`} sid={board.session} name="specboard" open={board.preview} reload onMessage={heard} />
    </div>
  );
}

// NoBoard says why there is no board: previews are off (as the agent's
// Previews list says), or no session has one open.
function NoBoard({ agent }: { agent?: AgentItem }) {
  return (
    <div className="board none" role="note">
      {agent ? <Why session={agent.session} /> : <p>{NONE}</p>}
    </div>
  );
}

const NONE = "No spec board is open. The editor opens one when you ask it in its chat.";

function Why({ session }: { session: string }) {
  const off = usePaneTab(session, "previews").data?.previewsOff;
  return <p>{off ? "Previews are off on this Jam, so the spec board can't show here." : NONE}</p>;
}
