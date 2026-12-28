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
  it("shows the Requisitioner and its ticket agents", async () => {
    tree();
    serve(dispatchOn);
    renderAdmin(adminBoot, at);
    expect(await screen.findByRole("link", { name: "jam-go" })).toHaveAttribute("href", ADMIN + "config/projects/donuts/agents/jam-go");
    expect(screen.getByText("2 of 3")).toBeInTheDocument();
    expect(screen.getByText("Jam-wide 5 of 8")).toBeInTheDocument();
    expect(screen.getByText("healthy")).toBeInTheDocument();
    expect(screen.getByText("gh-donuts")).toBeInTheDocument();
    // No tracker, labels or states: the units are Jam's own.
    expect(screen.queryByText("Tracker")).toBeNull();
    expect(screen.queryByText("States")).toBeNull();
    expect(screen.queryByText("Labels")).toBeNull();
    const row = screen.getByRole("link", { name: "DON-14" }).closest("tr")!;
    expect(screen.getByRole("link", { name: "DON-14" })).toHaveAttribute("href", "https://jam.example.com/app/work/DON-14");
    expect(within(row).getByText("Glaze picker keeps the last choice")).toBeInTheDocument();
    expect(within(row).getByRole("link", { name: /jam-go · ses_01m8/ })).toHaveAttribute("href", ADMIN + "agents/ses_01m8n52j6m6egqbr6b2ffbwxqv");
    // Off a branch there is nothing to edit.
    expect(screen.queryByText("Edit")).toBeNull();
    expect(screen.queryByRole("button", { name: "Turn off" })).toBeNull();
  });

  it("shows a gitlab pull-requests connection's instance", async () => {
    tree();
    serve({ ...dispatchOn, config: { ...dispatchConfig, pullRequests: "gl-donuts", gitlabUrl: "https://gl.example.com" } });
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("gl-donuts")).toBeInTheDocument();
    expect(screen.getByText(/on https:\/\/gl\.example\.com/)).toBeInTheDocument();
  });

  it("shows what serve hasn't reported as not known", async () => {
    tree();
    serve({ ...dispatchOn, status: undefined, tickets: [], jamWide: undefined });
    renderAdmin(adminBoot, at);
    expect(await screen.findByRole("link", { name: "jam-go" })).toBeInTheDocument();
    expect(screen.getAllByText(/not known/).length).toBeGreaterThan(1);
  });

  it("says Jam raises no agents without a block", async () => {
    tree();
    serve(dispatchOff);
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("Jam raises no agents for donuts' units.")).toBeInTheDocument();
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
      expect(screen.queryByLabelText("Connection")).toBeNull();
      expect(screen.queryByLabelText(/^Ready state/)).toBeNull();
      await user.type(screen.getByLabelText(/^Max concurrent/), "0");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("requisitioner.max-concurrent must be > 0")).toBeInTheDocument();
      await user.clear(screen.getByLabelText(/^Max concurrent/));
      await user.type(screen.getByLabelText(/^Max concurrent/), "3");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("2 of 3")).toBeInTheDocument();
      expect(sent[1]).toEqual({ role: "jam-go", maxConcurrent: 3, pollInterval: "", pullRequests: "", gitlabUrl: "" });
    });

    it("edits with the saved values", async () => {
      tree();
      serve(dispatchOn);
      const sent: DispatchSave[] = [];
      server.use(http.put(api, async ({ request }) => { sent.push(await request.json() as DispatchSave); return HttpResponse.json(dispatchOn); }));
      const user = userEvent.setup();
      renderAdmin(adminBoot, at);
      await user.click(await screen.findByText("Edit"));
      expect(screen.getByText("Edit dispatch")).toBeInTheDocument();
      expect(screen.getByLabelText(/^Poll interval/)).toHaveValue("10m");
      await user.selectOptions(screen.getByLabelText("Role"), "worker");
      await user.click(screen.getByRole("button", { name: "Save" }));
      await screen.findByText("2 of 3");
      expect(sent[0]).toEqual({ role: "worker", maxConcurrent: 3, pollInterval: "10m", pullRequests: "gh-donuts", gitlabUrl: "" });
    });

    it("offers GitHub and GitLab connections for pull requests, and a GitLab URL for a gitlab one", async () => {
      tree();
      serve(dispatchOn);
      const sent: DispatchSave[] = [];
      server.use(http.put(api, async ({ request }) => { sent.push(await request.json() as DispatchSave); return HttpResponse.json(dispatchOn); }));
      const user = userEvent.setup();
      renderAdmin(adminBoot, at);
      await user.click(await screen.findByText("Edit"));
      const prs = screen.getByLabelText("Pull requests");
      expect(within(prs).getAllByRole("option").map((o) => o.textContent)).toEqual(["— none —", "gh-donuts (github)", "gl-donuts (gitlab)"]);
      expect(screen.queryByLabelText(/^GitLab URL/)).toBeNull();
      await user.selectOptions(prs, "gl-donuts");
      await user.type(screen.getByLabelText(/^GitLab URL/), "https://gl.example.com");
      await user.click(screen.getByRole("button", { name: "Save" }));
      await screen.findByText("2 of 3");
      expect(sent[0]).toMatchObject({ pullRequests: "gl-donuts", gitlabUrl: "https://gl.example.com" });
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
      expect(await screen.findByText("Jam raises no agents for donuts' units.")).toBeInTheDocument();
      expect(deleted).toBe(true);
    });
  });
});
