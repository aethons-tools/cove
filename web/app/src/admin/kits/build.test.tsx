import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import { draftBuild, draftPage, draftView, kit } from "./fixtures";
import type { DraftEditor, DraftPage } from "../api/types";
import type { DraftBuildView } from "./DraftBuild";
import { setBranch } from "../branch/branch";

const at = ADMIN + "config/kits/web";
const api = "/app/admin/api/kits/web/draft";
// The draft's ETag is its quoted tree hash.
const page = (d = {}) => draftPage({ draft: draftView({ etag: '"t1"', ...d }) });
const base = (p: DraftPage, latest: (since: string) => DraftBuildView) => server.use(
  http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [] })),
  http.get("/app/admin/api/kits/web", () => HttpResponse.json(kit({ draft: { base: 2 } }))),
  http.get(api, () => HttpResponse.json(p)),
  http.get(api + "/build", ({ request }) => HttpResponse.json(latest(new URL(request.url).searchParams.get("since") ?? ""))),
);
const card = async () => (await screen.findByRole("heading", { name: "Build" })).closest(".mantine-Card-root") as HTMLElement;
const buildButton = async () => within(await card()).getByRole("button", { name: "Build" });

// The config edits show on a branch.
beforeEach(() => setBranch("jam/test"));
afterEach(() => setBranch(""));

describe("the Build card", () => {
  it("shows nothing but Build when the branch has no build", async () => {
    base(page(), () => draftBuild());
    renderAdmin(adminBoot, at);
    expect(await buildButton()).toBeEnabled();
    expect(within(await card()).queryByText(/succeeded|failed|changed since/)).toBeNull();
  });

  it("shows the latest build on open, and that the draft changed since", async () => {
    base(page({ etag: '"t2"' }), () => draftBuild({ id: "kdb_1", state: "succeeded", tree: "t1", tag: "jam-kit-draft:web-t1", digest: "sha256:img", current: false, log: "#1 done\n", log_end: 8 }));
    renderAdmin(adminBoot, at);
    const c = await card();
    expect(await within(c).findByText("jam-kit-draft:web-t1")).toBeInTheDocument();
    expect(within(c).getByText("sha256:img")).toBeInTheDocument();
    expect(within(c).getByText("The draft changed since this build.")).toBeInTheDocument();
    expect(within(c).getByLabelText("Build log")).toHaveTextContent("#1 done");
  });

  it("shows a failed build's error, and no notice while it is current", async () => {
    base(page(), () => draftBuild({ id: "kdb_1", state: "failed", tree: "t1", error: "step 3 exited 1", current: true }));
    renderAdmin(adminBoot, at);
    const c = await card();
    expect(await within(c).findByText("failed: step 3 exited 1")).toBeInTheDocument();
    expect(within(c).queryByText("The draft changed since this build.")).toBeNull();
  });

  it("is unavailable while the draft has problems", async () => {
    base(page({ problems: ["kit.yml: unknown field bogus"] }), () => draftBuild());
    renderAdmin(adminBoot, at);
    const b = await buildButton();
    expect(b).toBeDisabled();
    expect(b).toHaveAttribute("title", "Fix the problems first");
  });

  it("builds with the draft's ETag, follows the log, and shows the result", async () => {
    let polls = 0;
    const sinces: string[] = [];
    base(page(), (since) => {
      if (since === "0") return draftBuild();
      sinces.push(since);
      polls++;
      return polls === 1
        ? draftBuild({ id: "kdb_1", state: "running", tree: "t1", current: true, log: "#2 step\n", log_from: 6, log_end: 14 })
        : draftBuild({ id: "kdb_1", state: "succeeded", tree: "t1", tag: "jam-kit-draft:web-t1", digest: "sha256:img", current: true, log: "#3 ok\n", log_from: 14, log_end: 20 });
    });
    let sent: unknown;
    server.use(http.post(api + "/build", async ({ request }) => {
      sent = await request.json();
      return HttpResponse.json(draftBuild({ id: "kdb_1", state: "running", tree: "t1", current: true, log: "#1 go\n", log_end: 6 }));
    }));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await buildButton());
    await waitFor(() => expect(sent).toEqual({ etag: '"t1"' }));
    const c = await card();
    expect(within(c).getByRole("button", { name: "Build" })).toBeDisabled();
    expect(within(c).getByRole("button", { name: "Cancel" })).toBeInTheDocument();
    expect(await within(c).findByText("jam-kit-draft:web-t1", {}, { timeout: 4000 })).toBeInTheDocument();
    expect(within(c).getByLabelText("Build log")).toHaveTextContent("#1 go #2 step #3 ok");
    expect(sinces).toEqual(["6", "14"]);
    expect(within(c).queryByRole("button", { name: "Cancel" })).toBeNull();
    expect(within(c).getByRole("button", { name: "Build" })).toBeEnabled();
  });

  it("keeps a build it started when the opening read answers after it", async () => {
    base(page(), () => draftBuild({ id: "kdb_2", state: "running", tree: "t1", current: true, log: "", log_from: 6, log_end: 6 }));
    let answer!: () => void;
    const held = new Promise<void>((r) => { answer = r; });
    server.use(
      http.get(api + "/build", async ({ request }) => {
        if (new URL(request.url).searchParams.get("since") !== "0") return;
        await held;
        return HttpResponse.json(draftBuild({ id: "kdb_1", state: "failed", tree: "t1", error: "old one", current: true }));
      }),
      http.post(api + "/build", () => HttpResponse.json(draftBuild({ id: "kdb_2", state: "running", tree: "t1", current: true, log: "#1 go\n", log_end: 6 }))),
    );
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await buildButton());
    const c = await card();
    expect(await within(c).findByText("running…")).toBeInTheDocument();
    answer();
    await new Promise((r) => setTimeout(r, 50));
    expect(within(c).queryByText("failed: old one")).toBeNull();
    expect(within(c).getByText("running…")).toBeInTheDocument();
    expect(within(c).getByLabelText("Build log")).toHaveTextContent("#1 go");
  });

  it("marks a log it opens on with its start skipped", async () => {
    base(page(), () => draftBuild({ id: "kdb_1", state: "failed", tree: "t1", error: "step 9 exited 1", current: true, log: "#9 tail\n", log_from: 4096, log_end: 4104, log_skipped: true }));
    renderAdmin(adminBoot, at);
    const c = await card();
    expect(await within(c).findByText("failed: step 9 exited 1")).toBeInTheDocument();
    expect(within(c).getByLabelText("Build log").textContent).toBe("…\n#9 tail\n");
  });

  it("cancels a running build", async () => {
    let cancelled = false;
    base(page(), () => cancelled
      ? draftBuild({ id: "kdb_1", state: "failed", tree: "t1", error: "cancelled", current: true })
      : draftBuild({ id: "kdb_1", state: "running", tree: "t1", current: true, log: "#1 go\n", log_end: 6 }));
    server.use(http.post(api + "/build/cancel", () => {
      cancelled = true;
      return HttpResponse.json(draftBuild({ id: "kdb_1", state: "failed", tree: "t1", error: "cancelled", current: true, log: "#1 go\n", log_end: 6 }));
    }));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    const c = await card();
    await user.click(await within(c).findByRole("button", { name: "Cancel" }));
    expect(await within(c).findByText("failed: cancelled")).toBeInTheDocument();
    expect(cancelled).toBe(true);
  });

  it("shows a refusal's message in the card", async () => {
    base(page(), () => draftBuild());
    server.use(http.post(api + "/build", () => HttpResponse.json({ error: "test builds need a connected Studio Manager that builds images (runtime.studio-managers)", code: "unavailable" }, { status: 503 })));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await buildButton());
    expect(await within(await card()).findByText(/test builds need a connected Studio Manager/)).toBeInTheDocument();
  });

  it("asks before dropping the editor's unsaved text", async () => {
    const ed: DraftEditor = { path: "docs/a.md", label: "docs/a.md", mode: "0644", exec: false, size: 4, etag: "e1", editable: true, text: "# a\n", invisible: false, note: "" };
    base(page({ editor: ed }), () => draftBuild());
    let posts = 0;
    server.use(http.post(api + "/build", () => { posts++; return HttpResponse.json(draftBuild({ id: "kdb_1", state: "succeeded", tree: "t1", current: true })); }));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at + "?dfile=docs%2Fa.md");
    await user.type(await screen.findByLabelText("docs/a.md"), "more");
    await user.click(await buildButton());
    expect(await screen.findByText("You have unsaved changes in the editor. Discard them?")).toBeInTheDocument();
    await user.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Cancel" }));
    expect(posts).toBe(0);
    await user.click(await buildButton());
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Discard" }));
    await waitFor(() => expect(posts).toBe(1));
  });
});
