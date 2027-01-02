import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import { role } from "./fixtures";
import type { RoleDetail } from "../api/types";
import { setBranch } from "../branch/branch";

const tree = () => server.use(
  http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [] })),
  http.get("/app/admin/suggest", () => HttpResponse.json([])),
);
const at = ADMIN + "config/projects/acme/agents/coder";
const api = "/app/admin/api/projects/acme/roles/coder";
const serve = (d: RoleDetail = role()) => server.use(http.get(api, () => HttpResponse.json(d)));
const ok = (d: RoleDetail, message = "") => HttpResponse.json({ role: d, message });

afterEach(() => setBranch(""));

describe("a role's page outside a branch", () => {
  it("shows Request agent and the standing Reset, but no config edits", async () => {
    tree(); serve();
    renderAdmin(adminBoot, at);
    expect(await screen.findByRole("button", { name: "Request agent" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Reset" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Upgrade" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Delete" })).toBeNull();
    expect(screen.queryByRole("button", { name: "Dismiss" })).toBeNull();
    expect(screen.queryByText("Edit scope")).toBeNull();
    expect(screen.queryByRole("button", { name: "Save scope" })).toBeNull();
    expect(screen.queryByText(/managed ·/)).toBeNull();
  });

  it("shows the config edits once a branch is open", async () => {
    tree(); serve();
    setBranch("jam/me");
    renderAdmin(adminBoot, at);
    expect(await screen.findByRole("button", { name: "Delete" })).toBeInTheDocument();
    expect(screen.getByText("Edit scope")).toBeInTheDocument();
    expect(screen.queryByText(/managed ·/)).toBeNull();
  });
});

describe("a role's page", () => {
  beforeEach(() => setBranch("jam/test"));

  it("shows its facts and scope", async () => {
    tree(); serve();
    renderAdmin(adminBoot, at);
    expect(await screen.findByRole("heading", { name: "coder" })).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: "acme" })[0]).toHaveAttribute("href", ADMIN + "config/projects/acme");
    expect(screen.getByRole("link", { name: "web" })).toHaveAttribute("href", ADMIN + "config/kits/web");
    expect(screen.getByRole("link", { name: "claude-default" })).toHaveAttribute("href", ADMIN + "config/model-specs/claude-default");
    expect(screen.getByText("TTL 1h")).toBeInTheDocument();
    expect(screen.getByText("unregistered")).toBeInTheDocument();
    expect(screen.getByText("role mapping")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "ses_aa0009" })).toHaveAttribute("href", ADMIN + "agents/ses_9"); // a holder by its short id
    expect(screen.getByText("ses_aa0002")).toBeInTheDocument(); // the standing agent's short id
    expect(screen.getByText("ops · wake all")).toBeInTheDocument();
    expect(screen.getByText("No — its agents read only their own sessions.")).toBeInTheDocument();
  });

  it("shows when it observes sessions", async () => {
    tree(); serve(role({ observes: true }));
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("Observes sessions")).toBeInTheDocument();
    expect(screen.getByText("all, read-only")).toBeInTheDocument();
  });

  it("shows its cache profile, read-only", async () => {
    tree(); serve(role({ cache: [{ label: "TTL", value: "1h", unset: false }, { label: "Keep warm", value: "4h", unset: false }, { label: "Threshold", value: "30000 tokens", unset: false }] }));
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("Cache")).toBeInTheDocument();
    expect(screen.getByText("Keep warm")).toBeInTheDocument();
    expect(screen.getByText("4h")).toBeInTheDocument();
    expect(screen.getByText("30000 tokens")).toBeInTheDocument();
    expect(screen.queryByText("Edit cache")).not.toBeInTheDocument();
  });

  it("saves the scope from its prefilled form, and shows a refusal inline", async () => {
    tree(); serve();
    const sent: unknown[] = [];
    server.use(http.post(api + "/scope", async ({ request }) => {
      const b = await request.json(); sent.push(b);
      return sent.length === 1 ? HttpResponse.json({ error: 'kit "nope" does not exist', code: "bad_request" }, { status: 400 }) : ok(role({ ttl: "2h" }));
    }));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByText("Edit scope"));
    await user.click(screen.getByRole("button", { name: "Save scope" }));
    expect(await screen.findByText('kit "nope" does not exist')).toBeInTheDocument();
    expect(sent[0]).toEqual({ destinations: "gh=gh-pat,old", addressing: "user:*", ttl: "1h", kit: "web", modelSpec: "" });
    await user.click(screen.getByRole("button", { name: "Save scope" }));
    expect(await screen.findByText("TTL 2h")).toBeInTheDocument();
  });

  it("resets egress to the kit default after confirming", async () => {
    tree(); serve();
    server.use(http.delete(api + "/egress", () => ok(role({ egressManaged: false, egressDomains: [] }))));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByText("Edit egress"));
    await user.click(screen.getByRole("button", { name: "Reset to kit default" }));
    expect(await screen.findByText("Drop coder's egress policy and use the kit default?")).toBeInTheDocument();
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Reset to kit default" }));
    expect(await screen.findByText("Kit default — the role sets no egress policy.")).toBeInTheDocument();
  });

  it("saves allocation", async () => {
    tree(); serve();
    let sent: unknown;
    server.use(http.post(api + "/allocation", async ({ request }) => { sent = await request.json(); return ok(role()); }));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByText("Edit allocation"));
    await user.type(screen.getByLabelText("Idle after"), "4h");
    await user.click(screen.getByRole("button", { name: "Save allocation" }));
    await waitFor(() => expect(sent).toEqual({ maxEphemeral: "", maxPersonal: "2", maxPersonalPerOwner: "", idleAfter: "4h", nagEvery: "", reclaimAfter: "" }));
  });

  it("shows an empty placement as every manager", async () => {
    tree(); serve();
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("Placement")).toBeInTheDocument();
    expect(screen.getByText("Every manager, in registration order.")).toBeInTheDocument();
  });

  it("flags a listed manager that isn't registered", async () => {
    tree(); serve(role({ placementStrategy: "spread", placementManagers: ["mac-b", "gone"] }));
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("spread", { selector: "p" })).toBeInTheDocument();
    for (const b of screen.getAllByText(/1\. mac-b/)) expect(b).not.toHaveTextContent("not registered");
    for (const b of screen.getAllByText(/2\. gone/)) expect(b).toHaveTextContent("not registered");
  });

  it("saves placement: the strategy and the ordered managers", async () => {
    tree(); serve(role({ placementManagers: ["gone"] }));
    const sent: unknown[] = [];
    server.use(http.post(api + "/placement", async ({ request }) => {
      sent.push(await request.json());
      return ok(role({ placementStrategy: "roomiest", placementManagers: ["mac-b", "gone"] }));
    }));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByText("Edit placement"));
    await user.selectOptions(screen.getByLabelText("Strategy"), "roomiest");
    await user.selectOptions(screen.getByLabelText("Manager to add"), "mac-b");
    await user.click(screen.getByRole("button", { name: "Add" }));
    // Add only appends to the form's list: nothing is sent until Save.
    const form = within(screen.getByRole("button", { name: "Save placement" }).closest("form")!);
    expect(form.getByText(/1\. gone/)).toBeInTheDocument();
    expect(form.getByText(/2\. mac-b/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Move mac-b up" }));
    expect(form.getByText(/1\. mac-b/)).toBeInTheDocument();
    await user.hover(screen.getByRole("button", { name: "Remove gone" }));
    expect(await screen.findByRole("tooltip", { name: "Remove manager" })).toBeInTheDocument();
    expect(sent).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Save placement" }));
    await waitFor(() => expect(sent).toEqual([{ placementStrategy: "roomiest", placementManagers: ["mac-b", "gone"] }]));
    expect(await screen.findByText("roomiest", { selector: "p" })).toBeInTheDocument();
  });

  it("declares, upgrades and dismisses standing agents", async () => {
    const managed = role();
    tree(); serve(managed);
    server.use(
      http.post(api + "/standing", () => ok(managed)),
      http.post(api + "/standing/ic/upgrade", () => ok(managed, "upgrade of standing agent ic queued; Jam restarts it once the image is ready and the agent is idle")),
      http.delete(api + "/standing/ic", () => ok(role({ standing: [] }))),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "Upgrade" }));
    expect(await screen.findByText("Upgrade standing agent ic? It restarts on the current image; its conversation and workspace are kept.")).toBeInTheDocument();
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Upgrade" }));
    expect(await screen.findByText(/upgrade of standing agent ic queued/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(await screen.findByText("Dismiss standing agent ic? It stops, and its conversation and workspace are deleted.")).toBeInTheDocument();
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Dismiss" }));
    expect(await screen.findByText("No standing agents.")).toBeInTheDocument();
  });

  it("deletes and goes back to Agents", async () => {
    tree(); serve();
    server.use(
      http.delete(api, () => new HttpResponse(null, { status: 204 })),
      http.get("/app/admin/api/projects/acme/agents", () => HttpResponse.json({ project: "acme", roles: [], agents: [], canRequest: false })),
    );
    const user = userEvent.setup();
    const { router } = renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "Delete" }));
    expect(await screen.findByText("Delete role coder from acme?")).toBeInTheDocument();
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(ADMIN + "config/projects/acme/agents"));
  });

  it("says when the role doesn't exist", async () => {
    tree();
    server.use(http.get(api, () => HttpResponse.json({ error: "no such role", code: "not_found" }, { status: 404 })));
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("Role not found")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Back to roles" })).toHaveAttribute("href", ADMIN + "config/projects/acme/agents");
  });
});
