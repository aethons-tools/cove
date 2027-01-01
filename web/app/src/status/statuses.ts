import type { StatusTicket } from "../api/types";

// Status is a ticket's status on the view (metafore/books/architecture/usage/jam/status-view.md).
export type Status = "done" | "review" | "progress" | "ready" | "waiting" | "blocked" | "plan";

// MORNING is the statuses in the order of the morning: the lists' and the
// meters' order.
export const MORNING: Status[] = ["done", "review", "progress", "ready", "waiting", "blocked", "plan"];

// URGENT is the statuses in the order a district's markers and window take.
export const URGENT: Status[] = ["blocked", "review", "progress", "waiting", "ready", "plan", "done"];

// STATUS is each status's list heading, meter name, and tokens (the web/app
// page's "The look"): color for a dot, a marker, or a meter, text for text.
export const STATUS: Record<Status, { list: string; meter: string; color: string; text: string }> = {
  done: { list: "Done (last 48 h)", meter: "Done", color: "var(--st-done)", text: "var(--st-done-text)" },
  review: { list: "In review", meter: "In review", color: "var(--st-review)", text: "var(--st-review-text)" },
  progress: { list: "In progress", meter: "In progress", color: "var(--st-progress)", text: "var(--st-progress-text)" },
  ready: { list: "Ready, not blocked", meter: "Ready", color: "var(--st-ready)", text: "var(--st-ready-text)" },
  waiting: { list: "Ready, blocked", meter: "Ready, blocked", color: "var(--st-waiting)", text: "var(--st-waiting-text)" },
  blocked: { list: "Blocked", meter: "Blocked", color: "var(--st-blocked)", text: "var(--st-blocked-text)" },
  plan: { list: "Needs planning", meter: "Needs planning", color: "var(--st-plan)", text: "var(--st-plan-text)" },
};

// BLOCKER_COLOR is an outside blocker's marker: it has no status of its own.
export const BLOCKER_COLOR = "var(--blocker)";

export const statusOf = (t: StatusTicket): Status => (t.status in STATUS ? t.status as Status : "plan");

// Pointer is what the viewer last clicked, which their chat messages carry.
export type Pointer = { label: string; url: string };
