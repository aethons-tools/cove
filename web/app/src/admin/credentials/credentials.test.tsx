import { describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import type { CredentialRow, CredentialsResponse } from "../api/types";

const at = ADMIN + "config/credentials";
const cred = (c: Partial<CredentialRow> & { name: string }): CredentialRow => ({
  store: "managed", status: "ok", version: "1", updated: "2026-12-12T09:14:03Z", since_start: false, writable: true, exchange: "", used_by: [], ...c,
});
const list = (): CredentialsResponse => ({
  stores: [
    { name: "managed", kind: "gcp", where: "acme-jam, names starting jam-", writable: true },
    { name: "local", kind: "file", where: "/home/jam/.config/jam/credentials.yml", writable: false, condition: { severity: "warning", summary: "the file doesn't load", fix: "fix its YAML" } },
  ],
  credentials: [
    cred({ name: "github-pat", version: "4", used_by: [{ kind: "destination", name: "github" }, { kind: "role", name: "jam/editor" }] }),
    cred({ name: "jam-db", store: "local", version: "", writable: false, since_start: true, used_by: [{ kind: "serve-config", name: "store-postgres.password-cred" }] }),
    cred({ name: "linear-don-hook", store: "", status: "missing", version: "", updated: "", used_by: [{ kind: "connection", name: "linear-don" }] }),
    cred({ name: "vertex-gcp", exchange: "gcp", used_by: [{ kind: "destination", name: "vertex" }] }),
  ],
});
const base = (d = list()) => server.use(
  http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [] })),
  http.get("/app/admin/api/credentials", () => HttpResponse.json(d)),
);
const rowOf = (name: string) => screen.getByText(name, { selector: "p, span" }).closest("tr") as HTMLElement;

describe("credentials", () => {
  it("lists the stores and the credentials, with no value", async () => {
    base();
    renderAdmin(adminBoot, at);
    expect(await screen.findByRole("heading", { name: "Credentials", level: 2 })).toBeInTheDocument();
    expect(screen.getByText("Google Secret Manager")).toBeInTheDocument();
    expect(screen.getByText("the file doesn't load")).toBeInTheDocument();
    expect(screen.getByText("4 credentials")).toBeInTheDocument();
    expect(screen.queryByText("File not found")).toBeNull();

    const gh = rowOf("github-pat");
    expect(within(gh).getByText("OK")).toBeInTheDocument();
    expect(within(gh).getByText(/v4$/)).toBeInTheDocument();
    expect(within(gh).getByRole("link", { name: "github" })).toHaveAttribute("href", ADMIN + "config/destinations/github");
    expect(within(gh).getByRole("link", { name: "jam/editor" })).toHaveAttribute("href", ADMIN + "config/projects/jam/agents/editor");
    expect(within(gh).getByRole("button", { name: "Set value of github-pat" })).toBeInTheDocument();

    const db = rowOf("jam-db");
    expect(within(db).getByText("Read at start")).toBeInTheDocument();
    expect(within(db).getByText("store-postgres.password-cred").closest("a")).toBeNull();
    expect(within(db).queryByRole("button")).toBeNull();

    const hook = rowOf("linear-don-hook");
    expect(within(hook).getByText("Missing")).toBeInTheDocument();
    expect(within(hook).getByText("none")).toBeInTheDocument();
    expect(within(rowOf("vertex-gcp")).getByText("exchange: gcp")).toBeInTheDocument();
  });

  it("says a file store's file was not found", async () => {
    const d = list();
    d.stores[1] = { name: "local", kind: "file", where: "/home/jam/.config/jam/credentials.yml", writable: false, file_missing: true };
    base(d);
    renderAdmin(adminBoot, at);
    const local = (await screen.findByText("/home/jam/.config/jam/credentials.yml")).closest("tr") as HTMLElement;
    expect(within(local).getByText("File not found")).toBeInTheDocument();
    expect(within(local).queryByText("OK")).toBeNull();
  });

  it("sets a value in the store that supplies it, and never shows it", async () => {
    base();
    let sent: Record<string, unknown> = {};
    let path = "";
    server.use(http.post("/app/admin/api/credentials/:name", async ({ request, params }) => {
      sent = await request.json() as Record<string, unknown>;
      path = String(params.name);
      return HttpResponse.json({ version: "5" });
    }));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "Set value of github-pat" }));
    const value = screen.getByLabelText(/^Value/);
    expect(value).toHaveAttribute("type", "password");
    const store = screen.getByLabelText(/^Store/) as HTMLSelectElement;
    expect([...store.options].map((o) => o.value)).toEqual(["managed"]);
    await user.type(value, "s3cr3t");
    await user.click(screen.getByRole("button", { name: "Save value" }));
    await waitFor(() => expect(path).toBe("github-pat"));
    expect(sent).toEqual({ store: "managed", value: "s3cr3t" });
    await waitFor(() => expect(screen.queryByLabelText(/^Value/)).toBeNull());
    expect(screen.queryByText("s3cr3t")).toBeNull();
  });

  it("adds a new credential to a writable store", async () => {
    base();
    let sent: Record<string, unknown> = {};
    let path = "";
    server.use(http.post("/app/admin/api/credentials/:name", async ({ request, params }) => {
      sent = await request.json() as Record<string, unknown>;
      path = String(params.name);
      return HttpResponse.json({ version: "1" });
    }));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "+ new credential" }));
    expect([...(screen.getByLabelText(/^Store/) as HTMLSelectElement).options].map((o) => o.value)).toEqual(["managed"]);
    await user.type(screen.getByLabelText(/^Name/), "sentry-token");
    await user.type(screen.getByLabelText(/^Value/), "tok");
    await user.click(screen.getByRole("button", { name: "Add credential" }));
    await waitFor(() => expect(path).toBe("sentry-token"));
    expect(sent).toEqual({ store: "managed", value: "tok" });
  });

  it("shows a refusal inline and keeps the form", async () => {
    base();
    server.use(http.post("/app/admin/api/credentials/:name", () => HttpResponse.json({ error: "credential vertex-gcp is supplied by store managed, not other", code: "conflict" }, { status: 409 })));
    const user = userEvent.setup();
    renderAdmin(adminBoot, at);
    await user.click(await screen.findByRole("button", { name: "Set value of vertex-gcp" }));
    await user.type(screen.getByLabelText(/^Value/), "x");
    await user.click(screen.getByRole("button", { name: "Save value" }));
    expect(await screen.findByText(/supplied by store managed/)).toBeInTheDocument();
    expect(screen.getByLabelText(/^Value/)).toBeInTheDocument();
  });

  it("offers no new credential without a writable store", async () => {
    const d = list();
    d.stores = d.stores.map((s) => ({ ...s, writable: false }));
    d.credentials = d.credentials.map((c) => ({ ...c, writable: false }));
    base(d);
    renderAdmin(adminBoot, at);
    await screen.findByText("github-pat");
    expect(screen.queryByRole("button", { name: "+ new credential" })).toBeNull();
    expect(screen.queryByRole("button", { name: /^Set value/ })).toBeNull();
  });
});
