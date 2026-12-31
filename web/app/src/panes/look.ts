import { STATUS, type Status } from "../status/statuses";

// LANES are the lanes a todo unit is picked up from: in step with the status
// view's (internal/metafore/status, Classify).
const LANES = new Set(["autonomous", "attended"]);

// unitStatus is where a unit of work shows on the status view, from its
// status, its lane, and whether a blocker of it is still open, as the status
// view classifies a ticket (status-view.md) without its spec's Check;
// undefined for a canceled unit, which the view leaves out.
export function unitStatus(status: string, lane = "", waits = false): Status | undefined {
  switch (status) {
    case "canceled":
      return undefined;
    case "done":
      return "done";
    case "needs-input":
    case "blocked":
      return "blocked";
    case "in-review":
      return waits ? "blocked" : "review";
    case "in-progress":
      return waits ? "blocked" : "progress";
  }
  const queued = status === "ready" || status === "todo" && LANES.has(lane);
  if (!queued) return "plan";
  return waits ? "waiting" : "ready";
}

// statusColor is a unit's status color, the status view's (the architecture book's stage page,
// "The look"); a canceled unit is dim.
export function statusColor(status: string, lane = "", waits = false): string {
  const s = unitStatus(status, lane, waits);
  return s ? STATUS[s].color : "var(--sv-dim)";
}
