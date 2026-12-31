import { describe, expect, it } from "vitest";
import { render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider } from "react-router";
import { http, HttpResponse } from "msw";
import { server } from "../test/server";
import { theme } from "../theme";
import type { ProjectMap, StatusView } from "../api/types";
import { Status } from "../routes/Status";
import { BootContext } from "../BootContext";
import { boot } from "../test/render";
import { serve, view } from "./serve";

function renderStatus() {
  const router = createMemoryRouter([{ path: "/app/user/p/:project/status", element: <Status /> }],
    { initialEntries: ["/app/user/p/jam/status"] });
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={client}><BootContext value={boot}><RouterProvider router={router} /></BootContext></QueryClientProvider>
    </MantineProvider>,
  );
}

const YAML = "title: Jam\ndistricts:\n  - id: main\n    name: Main\n    at: [0, 0]\n    size: [4, 3]\n";

// serveMap answers GET …/map with each of reads in turn (the last one
// after), and PUT …/map with put; it returns the bodies put and the reads.
function serveMap(put: () => Response, ...reads: ProjectMap[]) {
  const got = { puts: [] as unknown[], reads: 0 };
  server.use(
    http.get("/app/user/api/projects/jam/map", () => HttpResponse.json(reads[Math.min(got.reads++, reads.length - 1)])),
    http.put("/app/user/api/projects/jam/map", async ({ request }) => {
      got.puts.push(await request.json());
      return put();
    }),
  );
  return got;
}

const approver = (over: Partial<StatusView> = {}) => serve(view({ canEditMap: true, ...over }));
const top = () => screen.findByRole("banner", { name: "Status" });
const editor = () => screen.findByRole("dialog", { name: "Edit map" });
const yaml = () => screen.getByRole<HTMLTextAreaElement>("textbox", { name: "Map YAML" });

async function openEditor() {
  const user = userEvent.setup();
  renderStatus();
  await user.click(await within(await top()).findByRole("button", { name: "Edit map" }));
  await editor();
  await waitFor(() => expect(yaml()).toHaveValue(YAML));
  return user;
}

describe("the map editor's buttons", () => {
  it("shows Edit map to an approver", async () => {
    approver();
    renderStatus();
    const bar = await top();
    expect(within(bar).getByRole("button", { name: "Edit map" })).toBeInTheDocument();
    expect(within(bar).queryByRole("button", { name: "Create map" })).toBeNull();
  });

  it("shows neither button to a member who isn't an approver", async () => {
    serve(view({ canEditMap: false }));
    renderStatus();
    const bar = await top();
    expect(within(bar).queryByRole("button", { name: "Edit map" })).toBeNull();
    expect(within(bar).queryByRole("button", { name: "Create map" })).toBeNull();
  });

  it("shows Create map to an approver of a project with no map, opening the starter map", async () => {
    approver({ map: undefined, mapMissing: true });
    serveMap(() => HttpResponse.json({ version: 1 }), { yaml: YAML, version: 0 });
    const user = userEvent.setup();
    renderStatus();
    const bar = await top();
    expect(within(bar).queryByRole("button", { name: "Edit map" })).toBeNull();
    await user.click(within(bar).getByRole("button", { name: "Create map" }));
    await screen.findByRole("dialog", { name: "Create map" });
    expect(screen.queryByRole("dialog", { name: "Edit map" })).toBeNull();
    await waitFor(() => expect(yaml()).toHaveValue(YAML));
  });
});

describe("the map editor", () => {
  it("saves the text with the version it read, and closes", async () => {
    approver();
    const got = serveMap(() => HttpResponse.json({ version: 8 }), { yaml: YAML, version: 7 });
    const user = await openEditor();
    await user.clear(yaml());
    await user.type(yaml(), "title: New");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Edit map" })).toBeNull());
    expect(got.puts).toEqual([{ yaml: "title: New", version: 7 }]);
  });

  it("lists each finding of a 422 above the text, and keeps the text", async () => {
    approver();
    serveMap(() => HttpResponse.json({
      error: "the map has errors", code: "invalid",
      findings: [
        { level: "error", code: "bad-map", file: "map.yml", line: 3, message: "district main: size must be two numbers" },
        { level: "error", code: "bad-map", file: "map.yml", line: 0, message: "no title" },
      ],
    }, { status: 422 }), { yaml: YAML, version: 7 });
    const user = await openEditor();
    await user.type(yaml(), "oops");
    await user.click(screen.getByRole("button", { name: "Save" }));
    const alert = await within(await editor()).findByRole("alert");
    expect(within(alert).getAllByRole("listitem").map((li) => li.textContent)).toEqual(
      ["line 3: district main: size must be two numbers", "no title"]);
    expect(yaml()).toHaveValue(YAML + "oops");
  });

  it("says on a 409 that someone saved the map, keeps the text, and Reload reads it again", async () => {
    approver();
    const theirs = "title: Theirs\ndistricts: []\n";
    const got = serveMap(() => HttpResponse.json({ error: "stale", code: "conflict", stale: true, version: 9 }, { status: 409 }),
      { yaml: YAML, version: 7 }, { yaml: theirs, version: 9 });
    const user = await openEditor();
    await user.type(yaml(), "mine");
    await user.click(screen.getByRole("button", { name: "Save" }));
    const alert = await within(await editor()).findByRole("alert");
    expect(alert).toHaveTextContent("Someone saved the map since you opened it.");
    expect(yaml()).toHaveValue(YAML + "mine");
    await user.click(within(alert).getByRole("button", { name: "Reload" }));
    await waitFor(() => expect(yaml()).toHaveValue(theirs));
    expect(screen.queryByRole("alert")).toBeNull();
    // A save after Reload sends the version read again.
    server.use(http.put("/app/user/api/projects/jam/map", async ({ request }) => {
      got.puts.push(await request.json());
      return HttpResponse.json({ version: 10 });
    }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Edit map" })).toBeNull());
    expect(got.puts).toEqual([{ yaml: YAML + "mine", version: 7 }, { yaml: theirs, version: 9 }]);
  });

  it("says on a 409 a concurrent save caused, with no version, that someone saved the map, with Reload", async () => {
    approver();
    serveMap(() => HttpResponse.json({ error: "stale", code: "conflict", stale: true }, { status: 409 }), { yaml: YAML, version: 7 });
    const user = await openEditor();
    await user.click(screen.getByRole("button", { name: "Save" }));
    const alert = await within(await editor()).findByRole("alert");
    expect(alert).toHaveTextContent("Someone saved the map since you opened it.");
    expect(within(alert).getByRole("button", { name: "Reload" })).toBeInTheDocument();
  });

  it("says Jam's error on a 409 that isn't stale, with no Reload", async () => {
    approver();
    serveMap(() => HttpResponse.json({ error: "this project's books are still on marks", code: "conflict" }, { status: 409 }), { yaml: YAML, version: 7 });
    const user = await openEditor();
    await user.click(screen.getByRole("button", { name: "Save" }));
    const alert = await within(await editor()).findByRole("alert");
    expect(alert).toHaveTextContent("this project's books are still on marks");
    expect(within(alert).queryByRole("button", { name: "Reload" })).toBeNull();
  });

  it("opens inside a narrow screen", async () => {
    const was = window.innerWidth;
    window.innerWidth = 400;
    try {
      approver();
      serveMap(() => HttpResponse.json({ version: 8 }), { yaml: YAML, version: 7 });
      await openEditor();
      expect((await editor()).style.left).toBe("8px");
    } finally {
      window.innerWidth = was;
    }
  });

  it("opens at x 80 on a wide screen", async () => {
    approver();
    serveMap(() => HttpResponse.json({ version: 8 }), { yaml: YAML, version: 7 });
    await openEditor();
    expect((await editor()).style.left).toBe("80px");
  });

  it("closes on Cancel and drops the text", async () => {
    approver();
    const got = serveMap(() => HttpResponse.json({ version: 8 }), { yaml: YAML, version: 7 });
    const user = await openEditor();
    await user.type(yaml(), "dropped");
    await user.click(screen.getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("dialog", { name: "Edit map" })).toBeNull();
    expect(got.puts).toEqual([]);
    await user.click(within(await top()).getByRole("button", { name: "Edit map" }));
    await waitFor(() => expect(yaml()).toHaveValue(YAML));
  });
});
