import { afterEach, describe, expect, it } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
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
});
