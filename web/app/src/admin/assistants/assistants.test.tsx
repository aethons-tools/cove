import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import { setBranch } from "../branch/branch";
import { assistant, assistantFields } from "./fixtures";

const base = () => server.use(http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [] })));
const at = ADMIN + "config/assistant-specs/haiku-assistant";
const row = { name: "haiku-assistant", modelId: "claude-haiku-4-5-20251001", provider: "anthropic", duties: ["triage", "focus"], usedBy: ["fast"] };
const list = (specs = [row]) => ({ specs, new: assistantFields({ modelId: "", principal: "", note: "" }), choices: assistant().choices });

describe("assistant specs on a branch", () => {
  beforeEach(() => setBranch("jam/test"));
  afterEach(() => setBranch(""));

  it("lists each spec's model, provider, duties and model-specs, and creates one", async () => {
    base();
    let sent: Record<string, unknown> = {};
    server.use(
      http.get("/app/admin/api/assistant-specs", () => HttpResponse.json(list())),
      http.post("/app/admin/api/assistant-specs", async ({ request }) => { sent = await request.json() as Record<string, unknown>; return HttpResponse.json({ id: "tiny", path: "config/assistant-specs/tiny" }, { status: 201 }); }),
      http.get("/app/admin/api/assistant-specs/tiny", () => HttpResponse.json(assistant({ name: "tiny" }))),
    );
    const user = userEvent.setup();
    const { router } = renderAdmin(adminBoot, ADMIN + "config/assistant-specs");
    expect(await screen.findByRole("link", { name: "haiku-assistant" })).toHaveAttribute("href", at);
    expect(screen.getByText("claude-haiku-4-5-20251001")).toBeInTheDocument();
    expect(screen.getByText("triage")).toBeInTheDocument();
    expect(screen.queryByText("links")).toBeNull();
    expect(screen.getByRole("link", { name: "fast" })).toHaveAttribute("href", ADMIN + "config/model-specs/fast");
    await user.click(screen.getByText("New assistant spec", { selector: "summary" }));
    await user.type(screen.getByLabelText(/^Name/), "tiny");
    await user.type(screen.getByLabelText(/^Model id/), "claude-haiku-4-5-20251001");
    await user.selectOptions(screen.getByLabelText(/^Principal credential/), "vertex-sa");
    await user.selectOptions(screen.getByLabelText(/^Provider \*/), "vertex");
    await user.click(screen.getByLabelText("Links"));
    await user.type(screen.getByLabelText(/^Triage timeout/), "2s");
    await user.click(screen.getByRole("button", { name: "Create assistant spec" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(ADMIN + "config/assistant-specs/tiny"));
    expect(sent).toMatchObject({ name: "tiny", modelId: "claude-haiku-4-5-20251001", principal: "vertex-sa", provider: "vertex",
      triage: true, focus: true, links: false, triageTimeout: "2s" });
  });

  it("edits a spec and shows a refusal inline, keeping what was typed", async () => {
    base();
    let sent: Record<string, unknown> = {};
    let refuse = true;
    server.use(
      http.get("/app/admin/api/assistant-specs/haiku-assistant", () => HttpResponse.json(assistant())),
      http.post("/app/admin/api/assistant-specs/haiku-assistant", async ({ request }) => {
        sent = await request.json() as Record<string, unknown>;
        if (refuse) return HttpResponse.json({ error: "duties: at least one of triage, focus or links must be true", code: "bad_request" }, { status: 400 });
        return HttpResponse.json(assistant({ fields: assistantFields({ focus: false }), duties: ["triage", "links"] }));
      }),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByText("Edit assistant spec", { selector: "summary" }));
    expect(screen.getByLabelText(/^Model id/)).toHaveValue("claude-haiku-4-5-20251001");
    for (const d of ["Triage", "Focus", "Links"]) await user.click(screen.getByLabelText(d));
    await user.click(screen.getByRole("button", { name: "Save assistant spec" }));
    expect(await screen.findByText("duties: at least one of triage, focus or links must be true")).toBeInTheDocument();
    expect(screen.getByLabelText("Triage")).not.toBeChecked();
    expect(sent).toMatchObject({ triage: false, focus: false, links: false });
    refuse = false;
    await user.click(screen.getByLabelText("Triage"));
    await user.click(screen.getByLabelText("Links"));
    await user.click(screen.getByRole("button", { name: "Save assistant spec" }));
    await waitFor(() => expect(sent).toMatchObject({ triage: true, focus: false, links: true }));
  });

  it("Cancel closes the form and drops what was typed", async () => {
    base();
    server.use(http.get("/app/admin/api/assistant-specs/haiku-assistant", () => HttpResponse.json(assistant())));
    const user = userEvent.setup();
    const { container } = renderAdmin(adminBoot, at);
    await user.click(await screen.findByText("Edit assistant spec", { selector: "summary" }));
    await user.type(screen.getByLabelText(/^Note/), " and more");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(container.querySelector("details")).not.toHaveAttribute("open");
    expect(screen.getByLabelText(/^Note/, { selector: "input" })).toHaveValue("Small model for triage, focus and links");
  });

  it("shows a refused delete naming the model-spec", async () => {
    base();
    server.use(
      http.get("/app/admin/api/assistant-specs", () => HttpResponse.json(list())),
      http.delete("/app/admin/api/assistant-specs/haiku-assistant", () =>
        HttpResponse.json({ error: "assistant spec is still referenced: \"haiku-assistant\" is named by model-spec fast", code: "conflict" }, { status: 409 })),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, ADMIN + "config/assistant-specs");
    await user.click(await screen.findByRole("button", { name: "Delete" }));
    expect(await screen.findByText("Delete assistant spec haiku-assistant?")).toBeInTheDocument();
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Delete" }));
    expect(await screen.findByText(/is named by model-spec fast/)).toBeInTheDocument();
  });
});

describe("assistant specs off a branch", () => {
  it("shows a spec's page without its editor", async () => {
    base();
    server.use(http.get("/app/admin/api/assistant-specs/haiku-assistant", () => HttpResponse.json(assistant({ fields: assistantFields({ triageTimeout: "2s" }), providerEnvKeys: ["CLOUD_ML_REGION"] }))));
    renderAdmin(adminBoot, at);
    expect(await screen.findByRole("heading", { name: "haiku-assistant" })).toBeInTheDocument();
    expect(screen.getByText("2s")).toBeInTheDocument();
    expect(screen.getByText("10s (default)")).toBeInTheDocument();
    expect(screen.getByText("CLOUD_ML_REGION")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "fast" })).toHaveAttribute("href", ADMIN + "config/model-specs/fast");
    expect(screen.queryByText("Edit assistant spec")).toBeNull();
  });

  it("says when it doesn't exist", async () => {
    base();
    server.use(http.get("/app/admin/api/assistant-specs/gone", () => HttpResponse.json({ error: "x", code: "not_found" }, { status: 404 })));
    renderAdmin(adminBoot, ADMIN + "config/assistant-specs/gone");
    expect(await screen.findByText("Assistant spec not found")).toBeInTheDocument();
  });
});
