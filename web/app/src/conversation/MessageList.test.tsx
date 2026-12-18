import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { theme } from "../theme";
import { MessageList } from "./MessageList";
import type { MessageRow } from "../api/types";

const msg = (seq: number): MessageRow => ({
  from: "spider", body: `<p>m${seq}</p>`, raw: `m${seq}`, plain: false, at: "09:00", time: new Date(2026, 11, 17, 9, seq).toISOString(),
  mine: false, seq, system: false, sysText: "", card: "",
});

// jsdom lays nothing out: each test sets the viewport's heights itself and
// fires the ResizeObserver callbacks the list registered.
let observers: ResizeObserverCallback[] = [];
beforeEach(() => {
  observers = [];
  vi.stubGlobal("ResizeObserver", class {
    constructor(cb: ResizeObserverCallback) { observers.push(cb); }
    observe() {} unobserve() {} disconnect() {}
  });
});
afterEach(() => { vi.unstubAllGlobals(); });

function setup() {
  const box = { scrollHeight: 1000, clientHeight: 400 };
  const { container } = render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={new QueryClient()}>
        <MemoryRouter>
          <MessageList messages={[msg(1), msg(2), msg(3)]} channel="chn_a" earlier={false} loadingEarlier={false} onEarlier={() => {}} />
        </MemoryRouter>
      </QueryClientProvider>
    </MantineProvider>,
  );
  const el = container.querySelector<HTMLElement>(".mantine-ScrollArea-viewport")!;
  let top = 0;
  Object.defineProperty(el, "scrollHeight", { configurable: true, get: () => box.scrollHeight });
  Object.defineProperty(el, "clientHeight", { configurable: true, get: () => box.clientHeight });
  Object.defineProperty(el, "scrollTop", {
    configurable: true, get: () => top,
    set: (v: number) => { top = Math.max(0, Math.min(v, box.scrollHeight - box.clientHeight)); },
  });
  el.scrollTop = el.scrollHeight;
  fireEvent.scroll(el); // the list knows it starts at the bottom
  const resize = () => act(() => { for (const cb of observers) cb([], {} as ResizeObserver); });
  const scrollTo = (v: number) => { el.scrollTop = v; fireEvent.scroll(el); };
  return { el, box, resize, scrollTo };
}

describe("MessageList", () => {
  it("stays at the bottom when content grows after render", () => {
    const { el, box, resize } = setup();
    expect(el.scrollTop).toBe(600);
    box.scrollHeight = 1300; // an image loaded
    resize();
    expect(el.scrollTop).toBe(900);
  });

  it("stays at the bottom when the viewport shrinks", () => {
    const { el, box, resize } = setup();
    box.clientHeight = 250; // the composer grew
    resize();
    expect(el.scrollTop).toBe(750);
  });

  it("stays pinned when a scroll event lands between growth and re-pin", () => {
    const { el, box, resize } = setup();
    box.scrollHeight = 1300;
    fireEvent.scroll(el); // 300 short of the bottom, but the reader did not scroll
    resize();
    expect(el.scrollTop).toBe(900);
  });

  it("leaves a reader who scrolled up where they are", () => {
    const { el, box, resize, scrollTo } = setup();
    scrollTo(200);
    box.scrollHeight = 1300;
    box.clientHeight = 250;
    resize();
    expect(el.scrollTop).toBe(200);
  });

  it("re-pins once the reader scrolls back to the bottom", () => {
    const { el, box, resize, scrollTo } = setup();
    scrollTo(200);
    box.scrollHeight = 1300;
    resize();
    expect(el.scrollTop).toBe(200);
    scrollTo(900);
    box.scrollHeight = 1600;
    resize();
    expect(el.scrollTop).toBe(1200);
  });
});
