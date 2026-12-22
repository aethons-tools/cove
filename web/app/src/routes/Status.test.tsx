import { describe, expect, it } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { delay, http, HttpResponse } from "msw";
import { server } from "../test/server";
import { boot, renderApp } from "../test/render";
import type { ScopeResponse } from "../api/types";

// serve answers the rail, each project's status view, and the scope,
// saving each PUT api/scope.
// refuse makes every save fail.
function serve(scope: ScopeResponse, refuse = false) {
  let saved = scope;
  server.use(
    http.get("/app/user/api/rail", () => HttpResponse.json({ unreadTotal: 0, me: [], work: [], agents: [], history: [] })),
    http.get("/app/user/api/projects/:project/status", ({ params }) => HttpResponse.json({ error: `no ${String(params.project)}` }, { status: 404 })),
    http.get("/app/user/api/scope", () => HttpResponse.json(saved)),
    http.put("/app/user/api/scope", async ({ request }) => {
      // A refusal comes late, after the picker has shown the new scope.
      if (refuse) return delay(100).then(() => HttpResponse.json({ error: "no" }, { status: 500 }));
      saved = { ...saved, ...(await request.json() as Partial<ScopeResponse>) };
      return new HttpResponse(null, { status: 204 });
    }),
  );
}

const all = (projects: string[]): ScopeResponse => ({ common: true, hidden: [], projects });

describe("an open status page when the scope changes", () => {
  it("goes to the first of the member's projects in scope when its project is hidden, replacing the page", async () => {
    serve(all(["acme", "cove", "jam"]));
    const user = userEvent.setup();
    const { router } = renderApp({ ...boot, projects: ["acme", "jam"] }, "/app/user/p/acme/status");
    await user.click(await screen.findByRole("button", { name: /All projects/ }));
    await user.click(await screen.findByRole("checkbox", { name: "acme" }));
    // cove is in scope but not theirs: jam.
    await waitFor(() => expect(router.state.location.pathname).toBe("/app/user/p/jam/status"));
    expect(router.state.historyAction).toBe("REPLACE");
  });

  it("stays on its project when the save is refused", async () => {
    serve(all(["acme", "cove", "jam"]), true);
    const user = userEvent.setup();
    const { router } = renderApp({ ...boot, projects: ["acme", "jam"] }, "/app/user/p/acme/status");
    await user.click(await screen.findByRole("button", { name: /All projects/ }));
    await user.click(await screen.findByRole("checkbox", { name: "acme" }));
    expect(await screen.findByText(/Couldn't save your scope/)).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "acme" })).toBeChecked());
    await new Promise((r) => setTimeout(r, 50));
    expect(router.state.location.pathname).toBe("/app/user/p/acme/status");
  });

  it("stays when none of the member's projects is in scope", async () => {
    serve(all(["acme", "cove", "jam"]));
    const user = userEvent.setup();
    const { router } = renderApp({ ...boot, projects: ["acme", "jam"] }, "/app/user/p/jam/status");
    await user.click(await screen.findByRole("button", { name: /All projects/ }));
    await user.click(await screen.findByRole("checkbox", { name: "acme" }));
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "acme" })).not.toBeChecked());
    await user.click(screen.getByRole("checkbox", { name: "jam" }));
    await waitFor(() => expect(screen.getByRole("checkbox", { name: "jam" })).not.toBeChecked());
    // Let a stray navigation land before checking it didn't.
    await new Promise((r) => setTimeout(r, 50));
    expect(router.state.location.pathname).toBe("/app/user/p/jam/status");
  });

  it("opens a project already out of scope, and stays there", async () => {
    serve({ ...all(["acme", "jam"]), hidden: ["acme"] });
    const { router } = renderApp({ ...boot, projects: ["acme", "jam"] }, "/app/user/p/acme/status");
    expect(await screen.findByRole("button", { name: /jam/ })).toBeInTheDocument();
    await new Promise((r) => setTimeout(r, 50));
    expect(router.state.location.pathname).toBe("/app/user/p/acme/status");
  });
});
