import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import { setBranch } from "../branch/branch";
import type { DispatchSave, ProjectDispatch } from "../api/types";
import { dispatchConfig, dispatchOff, dispatchOn } from "./fixtures";

const at = ADMIN + "config/projects/donuts/dispatch";
const api = "/app/admin/api/projects/donuts/requisitioner";
const tree = () => server.use(http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [] })));
const serve = (d: ProjectDispatch) => server.use(http.get(api, () => HttpResponse.json(d)));

afterEach(() => setBranch(""));

describe("project dispatch", () => {
  it("shows the tracker, states and ticket agents", async () => {
    tree();
    serve(dispatchOn);
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("DON")).toBeInTheDocument();
    expect(screen.getByText("via linear-don")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "jam-go" })).toHaveAttribute("href", ADMIN + "config/projects/donuts/agents/jam-go");
    expect(screen.getByText("2 of 3")).toBeInTheDocument();
    expect(screen.getByText("Jam-wide 5 of 8")).toBeInTheDocument();
    expect(screen.getByText("healthy")).toBeInTheDocument();
    expect(screen.getByText("Needs Input")).toBeInTheDocument();
    const row = screen.getByRole("link", { name: "DON-14" }).closest("tr")!;
    expect(screen.getByRole("link", { name: "DON-14" })).toHaveAttribute("href", "https://linear.app/donuts/issue/DON-14");
    expect(within(row).getByText("Glaze picker keeps the last choice")).toBeInTheDocument();
    expect(within(row).getByRole("link", { name: /jam-go · ses_01m8/ })).toHaveAttribute("href", ADMIN + "agents/ses_01m8n52j6m6egqbr6b2ffbwxqv");
    // Off a branch there is nothing to edit.
    expect(screen.queryByText("Edit")).toBeNull();
    expect(screen.queryByRole("button", { name: "Turn off" })).toBeNull();
  });

  it("shows what serve hasn't reported as not known", async () => {
    tree();
    serve({ ...dispatchOn, status: undefined, tickets: [], jamWide: undefined });
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("DON")).toBeInTheDocument();
    expect(screen.getAllByText(/not known/).length).toBeGreaterThan(1);
  });

  it("says Jam raises no agents without a block", async () => {
    tree();
    serve(dispatchOff);
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("Jam raises no agents for donuts' tickets.")).toBeInTheDocument();
    expect(screen.queryByText("Set up dispatch")).toBeNull();
  });

  describe("on a branch", () => {
    beforeEach(() => setBranch("jam/test"));

    it("sets dispatch up, keeping a refusal in the form", async () => {
      tree();
      serve(dispatchOff);
      const sent: DispatchSave[] = [];
      server.use(http.put(api, async ({ request }) => {
        const b = await request.json() as DispatchSave;
        sent.push(b);
        return b.maxConcurrent === 0
          ? HttpResponse.json({ error: "requisitioner.max-concurrent must be > 0", code: "bad_request" }, { status: 400 })
          : HttpResponse.json(dispatchOn);
      }));
      const user = userEvent.setup();
      renderAdmin(adminBoot, at);
      await user.click(await screen.findByText("Set up dispatch"));
      expect(screen.getByLabelText(/^Ready state/)).toHaveValue("status:ready"); // gh-donuts, the first connection
      await user.selectOptions(screen.getByLabelText("Connection"), "linear-don");
      await user.type(screen.getByLabelText(/^Team/), "DON");
      await user.type(screen.getByLabelText(/^Max concurrent/), "0");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("requisitioner.max-concurrent must be > 0")).toBeInTheDocument();
      expect(screen.getByLabelText(/^Team/)).toHaveValue("DON");
      await user.clear(screen.getByLabelText(/^Max concurrent/));
      await user.type(screen.getByLabelText(/^Max concurrent/), "3");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("2 of 3")).toBeInTheDocument();
      expect(sent[1]).toMatchObject({ connection: "linear-don", team: "DON", role: "jam-go", maxConcurrent: 3, dispatchLabel: "dispatch:",
        states: { ready: "Todo", done: "Done" } });
      expect(sent[1]).not.toHaveProperty("repo");
    });

    it("edits with the saved values, switching to a repo for a GitHub connection", async () => {
      tree();
      serve(dispatchOn);
      const sent: DispatchSave[] = [];
      server.use(http.put(api, async ({ request }) => { sent.push(await request.json() as DispatchSave); return HttpResponse.json(dispatchOn); }));
      const user = userEvent.setup();
      renderAdmin(adminBoot, at);
      await user.click(await screen.findByText("Edit"));
      expect(screen.getByText("Edit dispatch")).toBeInTheDocument();
      expect(screen.getByLabelText(/^Team/)).toHaveValue("DON");
      expect(screen.getByLabelText(/^Poll interval/)).toHaveValue("10m");
      await user.selectOptions(screen.getByLabelText("Connection"), "gh-donuts");
      expect(screen.getByLabelText(/^Ready state/)).toHaveValue("status:ready");
      expect(screen.queryByLabelText(/^Done/)).toBeNull();
      await user.type(screen.getByLabelText(/^Repo/), "acme/donuts");
      await user.click(screen.getByRole("button", { name: "Save" }));
      await screen.findByText("2 of 3");
      expect(sent[0]).toMatchObject({ connection: "gh-donuts", repo: "acme/donuts", maxConcurrent: 3, pollInterval: "10m", dispatchLabel: dispatchConfig.dispatchLabel });
    });

    it("offers GitHub and GitLab connections for pull requests", async () => {
      tree();
      const d = { ...dispatchOn, connections: [...dispatchOn.connections, { name: "gl-donuts", kind: "gitlab" }] };
      serve(d);
      const sent: DispatchSave[] = [];
      server.use(http.put(api, async ({ request }) => { sent.push(await request.json() as DispatchSave); return HttpResponse.json(d); }));
      const user = userEvent.setup();
      renderAdmin(adminBoot, at);
      await user.click(await screen.findByText("Edit"));
      const prs = screen.getByLabelText("Pull requests");
      expect(within(prs).getAllByRole("option").map((o) => o.textContent)).toEqual(["— none —", "gh-donuts (github)", "gl-donuts (gitlab)"]);
      await user.selectOptions(prs, "gl-donuts");
      await user.click(screen.getByRole("button", { name: "Save" }));
      await screen.findByText("2 of 3");
      expect(sent[0]).toMatchObject({ connection: "linear-don", pullRequests: "gl-donuts" });
    });

    it("turns dispatch off after a confirm", async () => {
      tree();
      serve(dispatchOn);
      let deleted = false;
      server.use(http.delete(api, () => { deleted = true; return HttpResponse.json(dispatchOff); }));
      const user = userEvent.setup();
      renderAdmin(adminBoot, at);
      await user.click(await screen.findByRole("button", { name: "Turn off" }));
      expect(await screen.findByText(/Ticket agents already running carry on/)).toBeInTheDocument();
      expect(deleted).toBe(false);
      await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Turn off" }));
      expect(await screen.findByText("Jam raises no agents for donuts' tickets.")).toBeInTheDocument();
      expect(deleted).toBe(true);
    });
  });
});
