import { useEffect } from "react";
import { useQueryClient, type InvalidateQueryFilters } from "@tanstack/react-query";

// useLiveEvents listens to /app/user/events, which carries only signals,
// never content (spec §2), and refetches what each one names; each refetch
// goes through the API's own checks. Without EventSource, or when the stream
// answers 204 (no live push), the queries' 30 s poll keeps things fresh.
export type LiveSource = (on: (event: string, data: string) => void) => () => void;

// eventSourceLive is the browser's own stream: open, changed, presence, board, books.
export const eventSourceLive: LiveSource = (on) => {
  const es = new EventSource("/app/user/events");
  for (const ev of ["open", "changed", "presence", "board", "books"]) {
    es.addEventListener(ev, (e) => on(ev, (e as MessageEvent<string> | undefined)?.data ?? ""));
  }
  return () => es.close();
};

// LIVE_KEY names the shared stream's lock and its channel.
const LIVE_KEY = "jam-live-events";

// sharedLive is one stream (open's) for all of the browser's tabs on this
// origin: the subscriber holding the lock opens it and passes each event on
// over a BroadcastChannel, where every other subscriber, in this tab or
// another, hears it; when that one goes (its tab closed), the next takes the
// lock and opens its own. Over HTTP/1.1 the browser allows 6 connections per
// origin, shared by all its tabs: a stream per tab, beside the Thinking
// feeds, held them all, and every other request waited.
export function sharedLive(open: LiveSource, locks: Pick<LockManager, "request">, channel: (name: string) => BroadcastChannel): LiveSource {
  return (on) => {
    const bc = channel(LIVE_KEY);
    bc.onmessage = (m: MessageEvent<{ event: string; data: string }>) => on(m.data.event, m.data.data);
    const ac = new AbortController();
    let close = () => {}, release = () => {};
    const hold = () => {
      if (ac.signal.aborted) return;
      close = open((event, data) => { on(event, data); bc.postMessage({ event, data }); });
      return new Promise<void>((r) => { release = r; });
    };
    locks.request(LIVE_KEY, { ifAvailable: true }, (lock) => {
      if (lock) return hold();
      if (ac.signal.aborted) return;
      // Another subscriber holds the stream, and its first open has gone by
      // unheard: this one hears an open of its own, so the stream's next
      // (a reconnect, or the one it opens when the stream is handed to it)
      // catches up.
      on("open", "");
      locks.request(LIVE_KEY, { signal: ac.signal }, hold).catch(() => {}); // given up while waiting
    }).catch(() => {});
    return () => { ac.abort(); close(); release(); bc.close(); };
  };
}

// browserLive is the browser's stream, shared by its tabs where it has Web
// Locks and BroadcastChannel, else the tab's own.
export const browserLive: LiveSource = (on) =>
  typeof navigator !== "undefined" && typeof navigator.locks?.request === "function" && typeof BroadcastChannel === "function"
    ? sharedLive(eventSourceLive, navigator.locks, (n) => new BroadcastChannel(n))(on)
    : eventSourceLive(on);

let source: LiveSource = browserLive;
export function setLiveSource(s?: LiveSource): void { source = s ?? browserLive; }

// LIVE_GAP is the least time between two rounds of refetches a tab's
// signals start: a busy jam sends `presence` up to 4 times a second (any
// session's status change), and each round refetches every query it names,
// in every tab. A signal inside the gap waits for its end, folded with the
// others.
export const LIVE_GAP = 1000;

// A refetch round's queries, by name: "session" is every session query,
// "status" those a status change can change. "books:<project>" and
// "status:<project>" are one project's, which "books" and "status" cover.
type Round = Set<string>;
const ROUND: Record<string, InvalidateQueryFilters> = {
  rail: { queryKey: ["rail"] },
  conversation: { queryKey: ["conversation"] },
  presence: { queryKey: ["presence"] },
  session: { queryKey: ["session"] },
  // A status change can't change Artifacts (it reads the whole channel), and
  // Timeline (a window of up to 200,000 events) waits for changed or its poll.
  sessionStatus: { queryKey: ["session"], predicate: (q) => q.queryKey[3] !== "artifacts" && q.queryKey[2] !== "timeline" },
  work: { queryKey: ["work"] },
  status: { queryKey: ["status"] },
  scope: { queryKey: ["scope"] },
  books: { queryKey: ["books"] },
};
const CHANGED = ["rail", "conversation", "presence", "session", "work", "status", "scope"];

// filterOf is a round name's queries: a ROUND entry, or "<name>:<project>"
// for the project's queries under ["<name>", project].
function filterOf(name: string): InvalidateQueryFilters {
  const i = name.indexOf(":");
  return i < 0 ? ROUND[name]! : { queryKey: [name.slice(0, i), name.slice(i + 1)] };
}

// booksRound is what a `books` signal refetches: the books and status of
// the project its data names, or every project's when it names none (an
// older server sends "1").
export function booksRound(data: string): string[] {
  return data === "" || data === "1" ? ["books", "status"] : [`books:${data}`, `status:${data}`];
}

export function useLiveEvents(): void {
  const client = useQueryClient();
  useEffect(() => {
    if (source === browserLive && typeof EventSource === "undefined") return;
    let round: Round = new Set(), last = -Infinity;
    let timer: ReturnType<typeof setTimeout> | undefined;
    // flush marks the round's queries stale; a hidden tab refetches none of
    // them until it is shown again (the queries' refetch on focus).
    const flush = () => {
      timer = undefined;
      last = Date.now();
      const refetchType = document.visibilityState === "hidden" ? "none" : "active";
      if (round.has("session")) round.delete("sessionStatus");
      for (const name of round) {
        const i = name.indexOf(":");
        if (i >= 0 && round.has(name.slice(0, i))) continue; // covered by the whole
        void client.invalidateQueries({ ...filterOf(name), refetchType });
      }
      round = new Set();
    };
    const refetch = (...names: string[]) => {
      for (const n of names) round.add(n);
      const wait = last + LIVE_GAP - Date.now();
      if (wait <= 0) flush();
      else timer ??= setTimeout(flush, wait);
    };
    // Signals sent while the stream was down are lost, so each reconnect
    // (every open after the first) catches up.
    let opened = false;
    const off = source((event, data) => {
      switch (event) {
        case "changed": refetch(...CHANGED); break;
        case "open":
          if (opened) refetch(...CHANGED, "books");
          opened = true;
          break;
        // The open board's editor listens for these.
        case "board": window.dispatchEvent(new CustomEvent("jam-board", { detail: data })); break;
        // A change to the books of a project the viewer reads, named by
        // data; the status view draws the project's map, which is in its
        // books.
        case "books": refetch(...booksRound(data)); break;
        // A status change, or one to what a session's status card shows.
        case "presence": refetch("rail", "presence", "sessionStatus"); break;
      }
    });
    return () => { off(); clearTimeout(timer); };
  }, [client]);
}

// useLiveChanged calls changed on each `changed` signal, and on each reconnect
// (signals sent while the stream was down are lost); enabled false listens
// to nothing. For a page outside the Inbox, such as the admin console.
export function useLiveChanged(changed: () => void, enabled = true): void {
  useEffect(() => {
    if (!enabled || (source === browserLive && typeof EventSource === "undefined")) return;
    let opened = false;
    return source((event) => {
      if (event === "changed" || (event === "open" && opened)) changed();
      if (event === "open") opened = true;
    });
  }, [changed, enabled]);
}
