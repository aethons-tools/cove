import { useEffect } from "react";
import { useQueryClient } from "@tanstack/react-query";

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
    locks.request(LIVE_KEY, { signal: ac.signal }, () => {
      if (ac.signal.aborted) return;
      close = open((event, data) => { on(event, data); bc.postMessage({ event, data }); });
      return new Promise<void>((r) => { release = r; });
    }).catch(() => {}); // given up while waiting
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

export function useLiveEvents(): void {
  const client = useQueryClient();
  useEffect(() => {
    if (source === browserLive && typeof EventSource === "undefined") return;
    const changed = () => {
      void client.invalidateQueries({ queryKey: ["rail"] });
      void client.invalidateQueries({ queryKey: ["conversation"] });
      void client.invalidateQueries({ queryKey: ["presence"] });
      void client.invalidateQueries({ queryKey: ["session"] });
      void client.invalidateQueries({ queryKey: ["work"] });
      void client.invalidateQueries({ queryKey: ["status"] });
      void client.invalidateQueries({ queryKey: ["scope"] });
    };
    // The status view draws the project's map, which is in its books.
    const books = () => {
      void client.invalidateQueries({ queryKey: ["books"] });
      void client.invalidateQueries({ queryKey: ["status"] });
    };
    // Signals sent while the stream was down are lost, so each reconnect
    // (every open after the first) catches up.
    let opened = false;
    return source((event, data) => {
      switch (event) {
        case "changed": changed(); break;
        case "open":
          // changed has the status views already.
          if (opened) { changed(); void client.invalidateQueries({ queryKey: ["books"] }); }
          opened = true;
          break;
        // The open board's editor listens for these.
        case "board": window.dispatchEvent(new CustomEvent("jam-board", { detail: data })); break;
        // An import changed a project's books the viewer reads.
        case "books": books(); break;
        case "presence":
          // A status change, or one to what a session's status card shows.
          void client.invalidateQueries({ queryKey: ["rail"] });
          void client.invalidateQueries({ queryKey: ["presence"] });
          // A status change can't change Artifacts (it reads the whole channel).
          void client.invalidateQueries({ queryKey: ["session"], predicate: (q) => q.queryKey[3] !== "artifacts" });
          break;
      }
    });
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
