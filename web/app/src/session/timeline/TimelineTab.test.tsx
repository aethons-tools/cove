import { afterEach, describe, expect, it } from "vitest";
import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { theme } from "../../theme";
import { PaneBody } from "../PaneTabs";
import type { TimelineView } from "./model";

const until = Date.now();
const iso = (minAgo: number) => new Date(until - minAgo * 60_000).toISOString();
const tl = (over: Partial<TimelineView> = {}): TimelineView => ({
  since: iso(60), until: iso(0),
  lanes: [
    { id: "status", kind: "status", label: "Status", parent: "" },
    { id: "model", kind: "model", label: "Model", parent: "" },
    { id: "tool:Bash", kind: "tool", label: "Bash", parent: "" },
    { id: "agent:1", kind: "subagent", label: "review the diff", parent: "" },
    { id: "agent:1/tool:Read", kind: "tool", label: "Read", parent: "agent:1" },
  ],
  spans: [
    { lane: "status", start: iso(30), end: iso(10), state: "working", stream: "s1", seq: 1 },
    { lane: "tool:Bash", start: iso(20), end: new Date(until - 20 * 60_000 + 12_400).toISOString(), label: "git fetch origin", stream: "s1", seq: 2 },
    { lane: "tool:Bash", start: iso(15), end: iso(14), label: "false", error: true, stream: "s1", seq: 3 },
    { lane: "agent:1/tool:Read", start: iso(12), end: iso(11), label: "main.go", stream: "s1", seq: 4 },
  ],
  marks: [{ at: iso(30), kind: "wake", label: "squawk, alarm" }],
  truncated: false, ...over,
});

// serve answers the timeline route with answer (null = 204); it records
// each request's window in hours.
function serve(answer: TimelineView | null) {
  const asked: number[] = [];
  server.use(http.get("/app/user/api/sessions/:id/timeline", ({ request }) => {
    const q = new URL(request.url).searchParams;
    asked.push((Date.parse(q.get("until")!) - Date.parse(q.get("since")!)) / 3_600_000);
    return answer ? HttpResponse.json(answer) : new HttpResponse(null, { status: 204 });
  }));
  render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <PaneBody id="ses_1" tab="timeline" busy={false} onAsk={() => {}} />
      </QueryClientProvider>
    </MantineProvider>,
  );
  return asked;
}

afterEach(() => localStorage.clear());

describe("the Timeline tab", () => {
  it("draws a row per lane, in the server's order, with the subagent's rows under it", async () => {
    serve(tl());
    const grid = await screen.findByRole("group", { name: "Timeline" });
    expect([...grid.querySelectorAll(".tl-row")].map((r) => r.getAttribute("aria-label"))).toEqual(["Status", "Model", "Bash", "review the diff", "Read"]);
    expect(within(grid).getByRole("group", { name: "Status" }).querySelector('[data-c="working"]')).not.toBeNull();
    expect(within(grid).getByRole("group", { name: "Bash" }).querySelector('[data-c="error"]')).not.toBeNull();
  });

  it("shows what a bar was, when it started and how long it took, when pointed at", async () => {
    serve(tl());
    const bar = await screen.findByLabelText(/^Bash · 12\.4 s · git fetch origin \(from /);
    fireEvent.mouseOver(bar);
    expect(screen.getByRole("tooltip")).toHaveTextContent(/Bash · 12\.4 s · git fetch origin\s*from \d\d:\d\d:\d\d/);
    fireEvent.mouseOver(screen.getByLabelText(/^Woken — squawk, alarm/));
    expect(screen.getByRole("tooltip")).toHaveTextContent(/^Woken — squawk, alarm · \d\d:\d\d:\d\d$/);
    fireEvent.mouseLeave(screen.getByRole("group", { name: "Timeline" }));
    expect(screen.queryByRole("tooltip")).toBeNull();
  });

  it("takes each bar and mark into the tab order, named by its label, and shows its tooltip on focus", async () => {
    const user = userEvent.setup();
    serve(tl());
    const grid = await screen.findByRole("group", { name: "Timeline" });
    const stops = within(grid).getAllByRole("img");
    expect(stops.map((el) => el.className)).toEqual(["tl-bar", "tl-bar", "tl-bar", "tl-bar", "tl-mark"]);
    expect(within(grid).getByRole("img", { name: /^Bash · 12\.4 s · git fetch origin \(from \d\d:\d\d:\d\d\)$/ })).toBe(stops[1]);
    expect(within(grid).getByRole("img", { name: /^Woken — squawk, alarm · \d\d:\d\d:\d\d$/ })).toBe(stops[4]);
    // From the first bar, Tab walks the bars row by row (the subagent's fold
    // button between), then the mark, then out of the timeline.
    act(() => stops[0]!.focus());
    expect(screen.getByRole("tooltip")).toHaveTextContent(/^Working · 20 min 0 s\s*from \d\d:\d\d:\d\d$/);
    await user.tab();
    expect(stops[1]).toHaveFocus();
    expect(screen.getByRole("tooltip")).toHaveTextContent(/Bash · 12\.4 s · git fetch origin\s*from \d\d:\d\d:\d\d/);
    await user.tab();
    await user.tab();
    expect(screen.getByRole("button", { name: /review the diff/ })).toHaveFocus();
    await user.tab();
    await user.tab();
    expect(stops[4]).toHaveFocus();
    expect(screen.getByRole("tooltip")).toHaveTextContent(/^Woken — squawk, alarm · \d\d:\d\d:\d\d$/);
    await user.tab();
    expect(screen.queryByRole("tooltip")).toBeNull();
  });

  it("draws parallel calls of one tool, opened by one event, as separate bars", async () => {
    const read = (file: string) => ({ lane: "tool:Read", start: iso(5), end: iso(4), label: file, stream: "s1", seq: 9 });
    serve(tl({ lanes: [{ id: "tool:Read", kind: "tool", label: "Read", parent: "" }], spans: [read("a.go"), read("b.go")] }));
    expect(await screen.findByLabelText(/^Read · .* · a\.go/)).toBeInTheDocument();
    expect(screen.getByLabelText(/^Read · .* · b\.go/)).toBeInTheDocument();
  });

  it("folds a subagent's rows when its name is clicked", async () => {
    const user = userEvent.setup();
    serve(tl());
    const fold = await screen.findByRole("button", { name: /review the diff/ });
    expect(fold).toHaveAttribute("aria-expanded", "true");
    await user.click(fold);
    expect(fold).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("group", { name: "Read" })).toBeNull();
  });

  it("starts at 1 h and asks again for the window picked", async () => {
    const user = userEvent.setup();
    const asked = serve(tl());
    await screen.findByRole("group", { name: "Timeline" });
    expect(asked).toEqual([1]);
    await user.click(screen.getByText("6 h"));
    await waitFor(() => expect(asked).toEqual([1, 6]));
    await user.click(screen.getByText("24 h"));
    await waitFor(() => expect(asked).toEqual([1, 6, 24]));
  });

  it("has a legend naming the colors", async () => {
    serve(tl());
    const legend = await screen.findByLabelText("Legend");
    for (const name of ["Working", "Idle", "Model", "Tool call", "Failed call", "Background task", "Subagent", "Wake", "Restart", "Lost events"]) {
      expect(within(legend).getByText(name)).toBeInTheDocument();
    }
  });

  it("says so when the window has no events", async () => {
    serve(null);
    expect(await screen.findByText(/No events in the last 1 h/)).toBeInTheDocument();
  });

  it("says so when the answer is truncated", async () => {
    serve(tl({ truncated: true }));
    expect(await screen.findByRole("status")).toHaveTextContent("more than the timeline can draw (20,000 bars or 200,000 events): it shows the newest ones");
  });

  it("zooms in on the stretch dragged across the axis, and Reset zoom goes back", async () => {
    const user = userEvent.setup();
    serve(tl());
    const grid = await screen.findByRole("group", { name: "Timeline" });
    expect(screen.getByRole("button", { name: "Reset zoom" })).toBeDisabled();
    expect(screen.getByLabelText(/^Read · /)).toBeInTheDocument();
    // The axis is 1000px wide: 500 to 775 is 30 to 13.5 min ago.
    const track = grid.querySelector<HTMLElement>(".tl-axis .tl-track")!;
    track.getBoundingClientRect = () => new DOMRect(0, 0, 1000, 20);
    fireEvent.pointerDown(track, { clientX: 500, button: 0, pointerId: 1 });
    fireEvent.pointerMove(track, { clientX: 775, pointerId: 1 });
    expect(grid.querySelector(".tl-sel")).toHaveStyle({ left: "50%", width: "27.5%" });
    fireEvent.pointerUp(track, { clientX: 775, pointerId: 1 });
    expect(grid.querySelector(".tl-sel")).toBeNull();
    expect(screen.queryByLabelText(/^Read · /)).toBeNull();
    const working = within(grid).getByRole("group", { name: "Status" }).querySelector<HTMLElement>('[data-c="working"]')!;
    expect(parseFloat(working.style.left)).toBeCloseTo(0);
    expect(parseFloat(working.style.width)).toBeCloseTo(100);

    await user.click(screen.getByRole("button", { name: "Reset zoom" }));
    expect(screen.getByRole("button", { name: "Reset zoom" })).toBeDisabled();
    expect(screen.getByLabelText(/^Read · /)).toBeInTheDocument();
    expect(parseFloat(working.style.left)).toBeCloseTo(50);
  });

  it("doesn't zoom on a click, or a wobble of a few pixels, and picking a window resets the zoom", async () => {
    const user = userEvent.setup();
    const asked = serve(tl());
    await screen.findByRole("group", { name: "Timeline" });
    await user.click(screen.getByText("24 h"));
    await waitFor(() => expect(asked).toEqual([1, 24]));
    const grid = await screen.findByRole("group", { name: "Timeline" });
    const track = grid.querySelector<HTMLElement>(".tl-axis .tl-track")!;
    track.getBoundingClientRect = () => new DOMRect(0, 0, 1000, 20);
    fireEvent.pointerDown(track, { clientX: 500, button: 0, pointerId: 1 });
    fireEvent.pointerUp(track, { clientX: 500, pointerId: 1 });
    expect(screen.getByRole("button", { name: "Reset zoom" })).toBeDisabled();
    // 3px of the 24 h window is over 4 min, but still a click.
    fireEvent.pointerDown(track, { clientX: 500, button: 0, pointerId: 1 });
    fireEvent.pointerUp(track, { clientX: 503, pointerId: 1 });
    expect(screen.getByRole("button", { name: "Reset zoom" })).toBeDisabled();
    fireEvent.pointerDown(track, { clientX: 100, button: 0, pointerId: 1 });
    fireEvent.pointerUp(track, { clientX: 300, pointerId: 1 });
    expect(screen.getByRole("button", { name: "Reset zoom" })).toBeEnabled();
    await user.click(screen.getByText("6 h"));
    expect(screen.getByRole("button", { name: "Reset zoom" })).toBeDisabled();
    await screen.findByRole("group", { name: "Timeline" });
  });

  it("shrinks idle stretches longer than a minute to gaps labeled with their length, with Compress idle", async () => {
    const user = userEvent.setup();
    serve(tl());
    const grid = await screen.findByRole("group", { name: "Timeline" });
    const working = within(grid).getByRole("group", { name: "Status" }).querySelector<HTMLElement>('[data-c="working"]')!;
    expect(parseFloat(working.style.left)).toBeCloseTo(50);
    const toggle = screen.getByRole("button", { name: "Compress idle" });
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    await user.click(toggle);
    expect(toggle).toHaveAttribute("aria-pressed", "true");
    // Idle from 60 to 30 min ago, and from 10 min ago on: each a 2% gap.
    expect(within(grid).getByText("30 min")).toBeInTheDocument();
    expect(within(grid).getByText("10 min")).toBeInTheDocument();
    expect(screen.getByLabelText(/^Idle · 30 min 0 s · from /)).toBeInTheDocument();
    expect(parseFloat(working.style.left)).toBeCloseTo(2);
    expect(parseFloat(working.style.width)).toBeCloseTo(96);
    await user.click(toggle);
    expect(within(grid).queryByText("30 min")).toBeNull();
    expect(parseFloat(working.style.left)).toBeCloseTo(50);
  });

  it("lists the bars as a table, sortable by lane, start, or duration", async () => {
    const user = userEvent.setup();
    serve(tl());
    await screen.findByRole("group", { name: "Timeline" });
    await user.click(screen.getByRole("button", { name: "Table" }));
    expect(screen.queryByRole("group", { name: "Timeline" })).toBeNull();
    const table = screen.getByRole("table", { name: "Timeline bars" });
    const lanes = () => within(table).getAllByRole("row").slice(1).map((r) => r.querySelector("td")!.textContent);
    const header = (name: string) => within(table).getByRole("columnheader", { name: new RegExp(`^${name}`) });
    expect(lanes()).toEqual(["Status", "Bash", "Bash", "review the diff › Read"]);
    expect(header("Start")).toHaveAttribute("aria-sort", "ascending");
    expect(within(table).getAllByRole("row")[2]).toHaveTextContent(/Bash\d\d:\d\d:\d\d12\.4 sgit fetch origin/);
    expect(within(table).getAllByRole("row")[3]).toHaveTextContent("false (failed)");

    await user.click(within(header("Duration")).getByRole("button"));
    expect(lanes()).toEqual(["Bash", "Bash", "review the diff › Read", "Status"]);
    expect(header("Duration")).toHaveAttribute("aria-sort", "ascending");
    await user.click(within(header("Duration")).getByRole("button"));
    expect(lanes()).toEqual(["Status", "Bash", "review the diff › Read", "Bash"]);
    expect(header("Duration")).toHaveAttribute("aria-sort", "descending");
    await user.click(within(header("Lane")).getByRole("button"));
    expect(lanes()).toEqual(["Status", "Bash", "Bash", "review the diff › Read"]);
    expect(header("Start")).toHaveAttribute("aria-sort", "none");

    await user.click(screen.getByRole("button", { name: "Table" }));
    expect(screen.getByRole("group", { name: "Timeline" })).toBeInTheDocument();
  });

  it("lists only the zoomed-in bars in the table", async () => {
    const user = userEvent.setup();
    serve(tl());
    const grid = await screen.findByRole("group", { name: "Timeline" });
    const track = grid.querySelector<HTMLElement>(".tl-axis .tl-track")!;
    track.getBoundingClientRect = () => new DOMRect(0, 0, 1000, 20);
    // 30 to 13.5 min ago: the Read call, 12 min ago, is outside.
    fireEvent.pointerDown(track, { clientX: 500, button: 0, pointerId: 1 });
    fireEvent.pointerUp(track, { clientX: 775, pointerId: 1 });
    await user.click(screen.getByRole("button", { name: "Table" }));
    const table = screen.getByRole("table", { name: "Timeline bars" });
    expect(within(table).getAllByRole("row").slice(1).map((r) => r.querySelector("td")!.textContent)).toEqual(["Status", "Bash", "Bash"]);
  });

  it("shows the table 1,000 rows at a time", async () => {
    const user = userEvent.setup();
    const spans = Array.from({ length: 2500 }, (_, i) => ({ lane: "tool:Bash", start: new Date(until - 50 * 60_000 + i).toISOString(), end: iso(1), stream: "s1", seq: i }));
    serve(tl({ spans }));
    await screen.findByRole("group", { name: "Timeline" });
    await user.click(screen.getByRole("button", { name: "Table" }));
    const table = screen.getByRole("table", { name: "Timeline bars" });
    expect(within(table).getAllByRole("row")).toHaveLength(1001);
    expect(screen.getByText("Showing 1,000 of 2,500 bars.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Show more" }));
    await user.click(screen.getByRole("button", { name: "Show more" }));
    expect(within(table).getAllByRole("row")).toHaveLength(2501);
    expect(screen.queryByRole("button", { name: "Show more" })).toBeNull();
  });

  it("draws at most 20,000 bars, the newest, and says so", async () => {
    const spans = Array.from({ length: 20_001 }, (_, i) => ({ lane: "tool:Bash", start: new Date(until - 50 * 60_000 + i).toISOString(), end: iso(1), stream: "s1", seq: i }));
    serve(tl({ spans }));
    expect(await screen.findByRole("status")).toHaveTextContent("it shows the newest ones");
    expect(screen.getByRole("group", { name: "Bash" }).querySelectorAll(".tl-bar")).toHaveLength(20_000);
  });
});
