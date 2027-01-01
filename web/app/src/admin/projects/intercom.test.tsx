import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import { project } from "./fixtures";
import type { SquawkRow } from "../api/types";
import { setBranch } from "../branch/branch";

const tree = () => server.use(http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [] })));
const at = ADMIN + "config/projects/acme/intercom";
const sq = (s: Partial<SquawkRow>): SquawkRow => ({ at: "Oct 28 10:00", from: "alice", fromId: "usr_1", fromShortId: "", agentId: "", channel: "eng", channelId: "chn_1", channelShortId: "chn_aa0001", project: "acme", body: "", plain: false, to: [], ...s });

// The config edits show on a branch.
beforeEach(() => setBranch("jam/test"));
afterEach(() => setBranch(""));

describe("project intercom", () => {
  it("adds and removes rooms", async () => {
    tree();
    let sent: unknown;
    server.use(
      http.get("/app/admin/api/projects/acme", ({ request }) => HttpResponse.json(project({ rooms: new URL(request.url).searchParams.get("section") === "intercom" ? [] : [] }))),
      http.post("/app/admin/api/projects/acme/rooms", async ({ request }) => { sent = await request.json(); return HttpResponse.json(project({ rooms: [{ name: "eng", connection: "", kind: "", ref: "", postOnly: false }] })); }),
      http.delete("/app/admin/api/projects/acme/rooms/eng", () => HttpResponse.json(project({ rooms: [] }))),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("No rooms.")).toBeInTheDocument();
    await user.click(screen.getByText("Add room", { selector: "summary" }));
    await user.type(screen.getByLabelText(/^Name/), "eng");
    // A room lives only in Jam: it binds no connection or ref.
    expect(screen.queryByLabelText(/^Connection/)).toBeNull();
    expect(screen.queryByLabelText(/^Ref/)).toBeNull();
    await user.click(screen.getByRole("button", { name: "Add room" }));
    await waitFor(() => expect(sent).toEqual({ name: "eng" }));
    expect(await screen.findByText("eng", { selector: "p" })).toBeInTheDocument();
    expect(screen.queryByRole("columnheader", { name: "Connection" })).toBeNull();
    await user.click(screen.getByRole("button", { name: "Remove" }));
    expect(await screen.findByText("Remove room eng from acme?")).toBeInTheDocument();
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove" }));
    expect(await screen.findByText("No rooms.")).toBeInTheDocument();
  });

  it("lists the projects it accepts sessions from, adds Any project and removes one", async () => {
    tree();
    const sent: unknown[] = [];
    server.use(
      http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project({ acceptSessionsFrom: ["executive"] }))),
      http.put("/app/admin/api/projects/acme/accept-sessions-from", async ({ request }) => {
        const body = await request.json() as { projects: string[] };
        sent.push(body);
        return HttpResponse.json(project({ acceptSessionsFrom: body.projects }));
      }),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    const section = () => screen.getByText("Accepts sessions from").closest<HTMLElement>(".mantine-Card-root")!;
    expect(await screen.findByText("executive")).toBeInTheDocument();
    await user.click(within(section()).getByText("Add project", { selector: "summary" }));
    const picker = within(section()).getByLabelText(/^Project/);
    expect(within(picker).getAllByRole("option").map((o) => o.textContent)).toEqual(["Any project", "ops"]);
    await user.selectOptions(picker, "*");
    await user.click(within(section()).getByRole("button", { name: "Add project" }));
    await waitFor(() => expect(sent).toEqual([{ projects: ["executive", "*"] }]));
    expect(await within(section()).findByText("Any project", { selector: "p" })).toBeInTheDocument();
    await user.click(within(section()).getAllByRole("button", { name: "Remove" })[0]!);
    expect(await screen.findByText("Stop accepting sessions from executive in acme?")).toBeInTheDocument();
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(sent).toEqual([{ projects: ["executive", "*"] }, { projects: ["*"] }]));
    await waitFor(() => expect(within(section()).queryByText("executive", { selector: "p" })).not.toBeInTheDocument());
  });

  it("says when no project is listed, and offers no edits off a branch", async () => {
    tree();
    setBranch("");
    server.use(http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project())));
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("No project is listed.")).toBeInTheDocument();
    expect(screen.queryByText("Add project")).not.toBeInTheDocument();
  });

  it("shows recent messages: markdown as HTML, plain as text", async () => {
    tree();
    server.use(http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project({ squawks: [
      sq({ body: "<p><strong>bold</strong></p>" }),
      sq({ body: "&lt;script&gt;alert(1)&lt;/script&gt;", plain: true, from: "bob" }), // squawkrender escapes a plain body
    ] }))));
    renderAdmin(adminBoot, at);
    expect((await screen.findByText("bold")).tagName).toBe("STRONG");
    expect(screen.getByText("<script>alert(1)</script>")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Full log" })).toHaveAttribute("href", ADMIN + "health/intercom?project=acme");
    // A channel filters the log by its short id, not its full id.
    expect(screen.getAllByRole("link", { name: "eng" })[0]).toHaveAttribute("href", ADMIN + "health/intercom?participant=chn_aa0001");
  });

  it("says when the log is unavailable", async () => {
    tree();
    server.use(http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project({ logConfigured: false }))));
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("The message log is unavailable.")).toBeInTheDocument();
  });
});
