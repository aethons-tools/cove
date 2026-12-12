import type { StatusTicket } from "../api/types";

// Status is a ticket's status on the view (metafore/books/architecture/usage/jam/status-view.md).
export type Status = "done" | "progress" | "ready" | "blocked" | "plan";

// MORNING is the statuses in the order of the morning: the lists' and the
// meters' order.
export const MORNING: Status[] = ["done", "progress", "ready", "blocked", "plan"];

// URGENT is the statuses in the order a district's markers and window take.
export const URGENT: Status[] = ["blocked", "progress", "ready", "plan", "done"];

// STATUS is each status's list heading, meter name, and colour.
export const STATUS: Record<Status, { list: string; meter: string; color: string }> = {
  done: { list: "Done (last 48 h)", meter: "Done", color: "#5fd38a" },
  progress: { list: "In progress", meter: "In progress", color: "#5aa9ff" },
  ready: { list: "Ready, not blocked", meter: "Ready", color: "#ffd23f" },
  blocked: { list: "Blocked", meter: "Blocked", color: "#ff5a5a" },
  plan: { list: "Needs planning", meter: "Needs planning", color: "#b48cff" },
};

// BLOCKER_COLOR is an outside blocker's marker: it has no status of its own.
export const BLOCKER_COLOR = "#cfc9da";

export const statusOf = (t: StatusTicket): Status => (t.status in STATUS ? t.status as Status : "plan");

// Pointer is what the viewer last clicked, which their chat messages carry.
export type Pointer = { label: string; url: string };
