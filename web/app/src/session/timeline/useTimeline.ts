import { useQuery } from "@tanstack/react-query";
import { apiGet, POLL_MS, type ApiError } from "../../api/client";
import type { TimelineView, WindowHours } from "./model";

const enc = encodeURIComponent;
const rfc3339 = (ms: number) => new Date(ms).toISOString().replace(/\.\d+Z$/, "Z");

// useTimeline is session id's timeline for the last hours, null when the
// window has nothing to draw (204). While the session runs (live) it reloads
// on push (the live "session" round) and every 30 s; an ended session's
// isn't a "session" query, so pushes leave it be.
export const useTimeline = (id: string, hours: WindowHours, live: boolean) => useQuery<TimelineView | null, ApiError>({
  queryKey: [live ? "session" : "session-ended", id, "timeline", hours],
  queryFn: async () => {
    const until = Date.now();
    const q = `since=${enc(rfc3339(until - hours * 3_600_000))}&until=${enc(rfc3339(until))}`;
    return (await apiGet<TimelineView | undefined>(`sessions/${enc(id)}/timeline?${q}`)) ?? null;
  },
  refetchInterval: live ? POLL_MS : false,
});
