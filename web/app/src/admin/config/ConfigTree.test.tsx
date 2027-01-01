import { afterEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, memberBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import { setLiveSource } from "../../live/useLiveEvents";
import type { ScopeResponse } from "../../api/types";
import type { TreeNode } from "../api/types";

const n = (path: string, label: string, children: TreeNode[] = [], extra: Partial<TreeNode> = {}): TreeNode =>
  ({ path, label, group: children.length > 0, badge: 0, badgeRed: false, badgeTitle: "", children, ...extra });

const nodes: TreeNode[] = [
  n("config/tracking", "Tracking"),
  n("config/projects", "Projects", [
    n("config/projects/acme", "acme", [
      n("config/projects/acme/members", "Members", [], { group: true }),
      n("config/projects/acme/agents", "Agents", [n("config/projects/acme/agents/coder", "coder", [], { badge: 1, badgeRed: true, badgeTitle: "1 broken" })], { badge: 1, badgeRed: true }),
    ], { badge: 1, badgeRed: true }),
  ], { badge: 1, badgeRed: true }),
  n("config/users", "Users", [n("config/users/usr_1", "alice")]),
  n("config/kits", "Kits", [], { group: true }),
];

const serveTree = () => server.use(http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes })));
const tree = () => screen.getByRole("navigation", { name: "Config" });

describe("the Config tree", () => {
  afterEach(() => localStorage.clear());

  it("opens the current page's branch and marks it", async () => {
    serveTree();
    renderAdmin(adminBoot, ADMIN + "config/projects/acme/agents/coder");
    const coder = await screen.findByRole("link", { name: /^coder/ });
    expect(coder).toHaveAttribute("aria-current", "page");
    expect(within(coder).getByLabelText("1 broken")).toHaveTextContent("1");
    expect(within(tree()).queryByRole("link", { name: "alice" })).toBeNull();
  });

  it("expands a group without navigating, and remembers it", async () => {
    serveTree();
    const user = userEvent.setup();
    const { router, unmount } = renderAdmin(adminBoot, ADMIN + "config/tracking");
    await user.hover(await screen.findByRole("button", { name: "Expand Users" }));
    expect(await screen.findByRole("tooltip", { name: "Expand" })).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Expand Users" }));
    expect(await screen.findByRole("link", { name: "alice" })).toBeInTheDocument();
    expect(await screen.findByRole("tooltip", { name: "Collapse" })).toBeInTheDocument();
    expect(router.state.location.pathname).toBe(ADMIN + "config/tracking");
    unmount();
    renderAdmin(adminBoot, ADMIN + "config/tracking");
    expect(await screen.findByRole("link", { name: "alice" })).toBeInTheDocument();
  });

  it("filters", async () => {
    serveTree();
    const user = userEvent.setup();
    renderAdmin(adminBoot, ADMIN + "config/tracking");
    await screen.findByRole("link", { name: /^Projects/ });
    await user.type(screen.getByPlaceholderText("Filter"), "ali");
    expect(await screen.findByRole("link", { name: "alice" })).toBeInTheDocument();
    await waitFor(() => expect(within(tree()).queryByRole("link", { name: /^Projects/ })).toBeNull());
  });

  it("navigates to a group's page", async () => {
    serveTree();
    server.use(http.get("/app/admin/api/kits", () => HttpResponse.json({ kits: [], canSource: false })));
    const user = userEvent.setup();
    const { router } = renderAdmin(adminBoot, ADMIN + "config/tracking");
    await user.click(await screen.findByRole("link", { name: "Kits" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(ADMIN + "config/kits"));
    expect(await screen.findByText("No kits.")).toBeInTheDocument();
  });

  it("still renders for a path that names nothing", async () => {
    serveTree();
    server.use(http.get("/app/admin/api/projects/gone", () => HttpResponse.json({ error: "no such project", code: "not_found" }, { status: 404 })));
    renderAdmin(adminBoot, ADMIN + "config/projects/gone");
    expect(await screen.findByRole("link", { name: /^Projects/ })).toBeInTheDocument();
    expect(await screen.findByText("Project not found")).toBeInTheDocument();
  });

  it("marks only the exact node current (names differing in case)", async () => {
    server.use(http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [
      n("config/projects", "Projects", [n("config/projects/Acme", "Acme"), n("config/projects/acme", "acme")]),
    ] })));
    renderAdmin(adminBoot, ADMIN + "config/projects/acme");
    await screen.findByRole("link", { name: "Acme" });
    expect(within(tree()).getByRole("link", { name: "acme" })).toHaveAttribute("aria-current", "page");
    expect(within(tree()).getByRole("link", { name: "Acme" })).not.toHaveAttribute("aria-current");
  });

  it("shows why the tree can't load", async () => {
    server.use(http.get("/app/admin/api/tree", () => HttpResponse.json({ error: "boom", code: "internal" }, { status: 500 })));
    renderAdmin(adminBoot, ADMIN + "config/tracking");
    expect(await screen.findByText(/boom/)).toBeInTheDocument();
  });

  describe("in the viewer's app scope", () => {
    afterEach(() => setLiveSource());
    const twoProjects = [
      n("config/tracking", "Tracking"),
      n("config/projects", "Projects", [n("config/projects/acme", "acme"), n("config/projects/my%20web", "my web")]),
      n("config/users", "Users", [n("config/users/usr_1", "alice")]),
      n("config/kits", "Kits", [], { group: true }),
      n("config/destinations", "Destinations", [], { group: true }),
      n("config/credentials", "Credentials"),
      n("config/model-specs", "Model Specs", [], { group: true }),
    ];
    let scope: ScopeResponse;
    const serve = () => server.use(
      http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: twoProjects })),
      http.get("/app/user/api/scope", () => HttpResponse.json(scope)),
    );
    const always = ["Tracking", "Users", "Kits", "Destinations", "Credentials", "Model Specs"];

    it("hides a project cleared, and keeps the groups of no project", async () => {
      scope = { common: true, hidden: ["my web"], projects: ["acme", "my web"] };
      serve();
      renderAdmin(memberBoot, ADMIN + "config/projects/acme");
      await screen.findByRole("navigation", { name: "Config" });
      expect(await within(tree()).findByRole("link", { name: "acme" })).toBeInTheDocument();
      await waitFor(() => expect(within(tree()).queryByRole("link", { name: "my web" })).toBeNull());
      for (const name of always) expect(within(tree()).getByRole("link", { name })).toBeInTheDocument();
    });

    it("keeps every project, and the groups of no project, with Common cleared", async () => {
      scope = { common: false, hidden: [], projects: ["acme", "my web"] };
      serve();
      renderAdmin(memberBoot, ADMIN + "config/projects/acme");
      await screen.findByRole("navigation", { name: "Config" });
      expect(await within(tree()).findByRole("link", { name: "my web" })).toBeInTheDocument();
      expect(within(tree()).getByRole("link", { name: "acme" })).toBeInTheDocument();
      for (const name of always) expect(within(tree()).getByRole("link", { name })).toBeInTheDocument();
    });

    it("follows a changed signal", async () => {
      let emit: (event: string, data: string) => void = () => {};
      setLiveSource((on) => { emit = on; return () => {}; });
      scope = { common: true, hidden: [], projects: ["acme", "my web"] };
      serve();
      renderAdmin(memberBoot, ADMIN + "config/projects/acme");
      await screen.findByRole("navigation", { name: "Config" });
      expect(await within(tree()).findByRole("link", { name: "my web" })).toBeInTheDocument();
      scope = { common: true, hidden: ["acme"], projects: ["acme", "my web"] };
      emit("changed", "");
      await waitFor(() => expect(within(tree()).queryByRole("link", { name: "acme" })).toBeNull());
    });
  });
});
