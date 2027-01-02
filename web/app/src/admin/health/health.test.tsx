import { describe, expect, it } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import type { ChannelLog, Health, HealthRow, SilenceRequest, SquawkRow } from "../api/types";

const base = () => server.use(
  http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [] })),
  http.get("/app/admin/suggest", () => HttpResponse.json([])),
);
const health = (h: Partial<Health> = {}): Health => ({ open: [], resolved: [], silences: "", canSilence: false, silenceNote: "", ...h });
const cond = (c: Partial<HealthRow> = {}): HealthRow => ({ key: "mgr:m1", severity: "critical", summary: "manager m1 is down", fix: "", detail: "", age: "5m", lasted: "", ...c });

describe("Health", () => {
  it("shows open conditions with their fix, the resolved ones, and Silences", async () => {
    base();
    server.use(http.get("/app/admin/api/health", () => HttpResponse.json(health({
      open: [{ key: "mgr:m1", severity: "critical", summary: "manager m1 is down", fix: "jam manager restart m1", detail: "dial refused", age: "5m", lasted: "" }],
      resolved: [{ key: "kit:k", severity: "warning", summary: "kit k stale", fix: "", detail: "", age: "1h", lasted: "2h" }],
      silences: "http://am.example/#/silences",
    }))));
    renderAdmin(adminBoot, ADMIN + "health");
    expect(await screen.findByText("manager m1 is down")).toBeInTheDocument();
    expect(screen.getByText("critical")).toBeInTheDocument();
    expect(screen.getByText("jam manager restart m1")).toBeInTheDocument();
    expect(screen.getByText(/lasted 2h, resolved 1h ago/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Silences ↗" })).toHaveAttribute("href", "http://am.example/#/silences");
    expect(screen.getByRole("link", { name: "Channel log" })).toHaveAttribute("href", ADMIN + "health/intercom");
  });

  it("colours each open condition's badge by its severity; resolved ones stay grey", async () => {
    base();
    const cond = (key: string, severity: string) => ({ key, severity, summary: `a ${severity} one`, fix: "", detail: "", age: "1m", lasted: "" });
    server.use(http.get("/app/admin/api/health", () => HttpResponse.json(health({
      open: [cond("k:c", "critical"), cond("k:w", "warning"), cond("k:i", "info"), cond("k:x", "odd")],
      resolved: [{ ...cond("k:r", "warning"), summary: "an old warning", lasted: "1h" }],
    }))));
    renderAdmin(adminBoot, ADMIN + "health");
    await screen.findByText("a warning one");
    // Each badge's colour, from its CSS variables.
    const colour = (key: string) => document.getElementById(`cond-${key}`)!.querySelector(".mantine-Badge-root")!.getAttribute("style");
    expect(colour("k:c")).toContain("--mantine-color-red-");
    expect(colour("k:w")).toContain("--mantine-color-yellow-");
    expect(colour("k:i")).toContain("--mantine-color-gray-");
    expect(colour("k:x")).toContain("--mantine-color-gray-"); // an unknown severity
    const old = screen.getByText("an old warning").parentElement!.querySelector(".mantine-Badge-root")!;
    expect(old).toHaveTextContent("warning");
    expect(old.getAttribute("style")).toContain("--mantine-color-gray-");
  });

  it("says when there's nothing", async () => {
    base();
    server.use(http.get("/app/admin/api/health", () => HttpResponse.json(health())));
    renderAdmin(adminBoot, ADMIN + "health");
    expect(await screen.findByText("Nothing needs attention.")).toBeInTheDocument();
    expect(screen.getByText("None.")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Silences ↗" })).toBeNull();
  });

  it("shows who silenced a condition and until when, and offers to silence the others", async () => {
    base();
    let asked: SilenceRequest | undefined;
    const silenced = cond({ key: "kit:k", summary: "kit k stale", silence: { by: "alice", until: "Jan 2 19:00", left: "3h", comment: "deploying" } });
    server.use(
      http.get("/app/admin/api/health", () => HttpResponse.json(health({ canSilence: true, open: [cond(), silenced] }))),
      http.post("/app/admin/api/health/silence", async ({ request }) => {
        asked = await request.json() as SilenceRequest;
        return HttpResponse.json(health({ canSilence: true, open: [cond({ silence: { by: "Local admin", until: "Jan 3 00:00", left: "24h", comment: "" } }), silenced] }));
      }),
    );
    renderAdmin(adminBoot, ADMIN + "health");
    expect(await screen.findByText("by alice until Jan 2 19:00 (3h left)")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Silence kit:k for 4h" })).toBeNull();
    expect(screen.getByRole("button", { name: "Silence mgr:m1 for 4h" })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Silence mgr:m1 for 24h" }));
    expect(await screen.findByText("by Local admin until Jan 3 00:00 (24h left)")).toBeInTheDocument();
    expect(asked).toEqual({ key: "mgr:m1", hours: 24 });
    expect(screen.queryByRole("button", { name: /^Silence / })).toBeNull();
  });

  it("says why it can't silence, and offers no buttons", async () => {
    base();
    server.use(http.get("/app/admin/api/health", () => HttpResponse.json(health({ open: [cond()], silenceNote: "Alertmanager is unreachable, so silences aren't shown and conditions can't be silenced: dial refused" }))));
    renderAdmin(adminBoot, ADMIN + "health");
    expect(await screen.findByText(/Alertmanager is unreachable/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /^Silence / })).toBeNull();
  });

  it("shows a failed silence", async () => {
    base();
    server.use(
      http.get("/app/admin/api/health", () => HttpResponse.json(health({ canSilence: true, open: [cond()] }))),
      http.post("/app/admin/api/health/silence", () => HttpResponse.json({ error: "silencing in Alertmanager: 500", code: "bad_gateway" }, { status: 502 })),
    );
    renderAdmin(adminBoot, ADMIN + "health");
    await userEvent.click(await screen.findByRole("button", { name: "Silence mgr:m1 for 4h" }));
    expect(await screen.findByText("silencing in Alertmanager: 500")).toBeInTheDocument();
  });
});

const row = (s: Partial<SquawkRow> = {}): SquawkRow => ({
  at: "2026-10-28 10:00:00", from: "alice", fromId: "human:alice", fromShortId: "", agentId: "", channel: "", channelId: "", channelShortId: "", project: "acme", body: "<p>please HOLD</p>", plain: false,
  to: [{ target: "actor:cove-1", external: false }], ...s,
});

describe("the channel log", () => {
  it("reads its filters from the URL, flags a bad date and shows legacy recipients", async () => {
    base();
    let asked = "";
    server.use(http.get("/app/admin/api/intercom", ({ request }) => {
      asked = new URL(request.url).search;
      return HttpResponse.json({ configured: true, legacy: true, filtered: true, badDate: true, rows: [row()] } satisfies ChannelLog);
    }));
    renderAdmin(adminBoot, ADMIN + "health/intercom?log=legacy&since=bad");
    expect(await screen.findByText("Ignored an unparseable date (expected YYYY-MM-DD).")).toBeInTheDocument();
    expect(asked).toContain("log=legacy");
    expect(asked).toContain("since=bad");
    expect(screen.getByRole("combobox", { name: "Log" })).toHaveValue("legacy");
    expect(screen.getByText("actor:cove-1")).toBeInTheDocument();
    expect(screen.getByText("internal")).toBeInTheDocument();
  });

  it("Filter puts the fields in the URL, keeping the log", async () => {
    base();
    server.use(http.get("/app/admin/api/intercom", () => HttpResponse.json({ configured: true, legacy: true, filtered: false, badDate: false, rows: [] } satisfies ChannelLog)));
    const { router } = renderAdmin(adminBoot, ADMIN + "health/intercom?log=legacy");
    await userEvent.type(await screen.findByRole("textbox", { name: "Body contains" }), "x");
    await userEvent.click(screen.getByRole("button", { name: "Filter" }));
    await waitFor(() => expect(new URLSearchParams(router.state.location.search).get("q")).toBe("x"));
    expect(new URLSearchParams(router.state.location.search).get("log")).toBe("legacy");
    await userEvent.click(screen.getByRole("button", { name: "Reset" }));
    await waitFor(() => expect(router.state.location.search).toBe("?log=legacy"));
  });

  it("titles an author with its short id, and suggests each log's participants", async () => {
    base();
    const kinds: string[] = [];
    server.use(
      http.get("/app/admin/suggest", ({ request }) => { kinds.push(new URL(request.url).searchParams.get("kind") ?? ""); return HttpResponse.json([]); }),
      http.get("/app/admin/api/intercom", ({ request }) => {
        const legacy = new URL(request.url).searchParams.get("log") === "legacy";
        return HttpResponse.json({ configured: true, legacy, filtered: false, badDate: false,
          rows: legacy ? [] : [row({ from: "j.coder", fromId: "ses_01jc3d9q7rzzzzzzzzzzzzzzzz", fromShortId: "ses_aa0003", agentId: "ses_01jc3d9q7rzzzzzzzzzzzzzzzz", to: [] })] } satisfies ChannelLog);
      }),
    );
    const { unmount } = renderAdmin(adminBoot, ADMIN + "health/intercom");
    expect(await screen.findByRole("link", { name: "j.coder" })).toHaveAttribute("title", "ses_aa0003");
    await waitFor(() => expect(kinds).toContain("participants"));
    expect(kinds).not.toContain("legacy-participants");
    unmount();
    renderAdmin(adminBoot, ADMIN + "health/intercom?log=legacy");
    await waitFor(() => expect(kinds).toContain("legacy-participants"));
  });

  it("says when the log isn't configured", async () => {
    base();
    server.use(http.get("/app/admin/api/intercom", () => HttpResponse.json({ configured: false, legacy: false, filtered: false, badDate: false, rows: [] } satisfies ChannelLog)));
    renderAdmin(adminBoot, ADMIN + "health/intercom");
    expect(await screen.findByText("The message log is unavailable.")).toBeInTheDocument();
  });
});
