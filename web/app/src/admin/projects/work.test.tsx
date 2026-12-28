import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { http, HttpResponse } from "msw";
import { server } from "../../test/server";
import { adminBoot, renderAdmin } from "../test/render";
import { ADMIN } from "../paths";
import { project } from "./fixtures";
import { setBranch } from "../branch/branch";
import type { ProjectWorkSave } from "../api/types";

const tree = () => server.use(http.get("/app/admin/api/tree", () => HttpResponse.json({ nodes: [] })));
const at = ADMIN + "config/projects/acme/work";

afterEach(() => setBranch(""));

describe("project work", () => {
  // serving answers acme with prefix and records each save, answered by answer.
  const serving = (prefix: string, answer: (b: ProjectWorkSave) => Response) => {
    tree();
    const sent: ProjectWorkSave[] = [];
    server.use(
      http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project({ keyPrefix: prefix, nextKey: prefix ? prefix + "-42" : "" }))),
      http.put("/app/admin/api/projects/acme/work", async ({ request }) => {
        const body = await request.json() as ProjectWorkSave;
        sent.push(body);
        return answer(body);
      }),
    );
    return sent;
  };

  describe("on a branch", () => {
    beforeEach(() => setBranch("jam/test"));

    it("shows the key prefix and the next key, and edits the prefix", async () => {
      const sent = serving("COV", (b) => HttpResponse.json(project({ keyPrefix: b.keyPrefix, nextKey: b.keyPrefix + "-1" })));
      const user = userEvent.setup();
      renderAdmin(adminBoot, at);
      expect(await screen.findByText("COV")).toBeInTheDocument();
      expect(screen.getByText("COV-42")).toBeInTheDocument();
      expect(screen.queryByRole("textbox", { name: "Key prefix" })).toBeNull();

      await user.click(screen.getByRole("button", { name: "Edit" }));
      const input = screen.getByRole("textbox", { name: "Key prefix" });
      await user.clear(input);
      await user.type(input, "jam");
      await user.click(screen.getByRole("button", { name: "Save" }));
      await waitFor(() => expect(sent).toEqual([{ keyPrefix: "JAM" }]));
      // Saved: back to viewing, showing the answer.
      expect(await screen.findByText("JAM-1")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Edit" })).toBeInTheDocument();
    });

    it("shows a refusal at the key prefix", async () => {
      serving("", () => HttpResponse.json({ error: "work.key-prefix: project web's units have keys WEB-<n>", code: "bad_request",
        errors: [{ field: "keyPrefix", message: "project web's units have keys with it" }] }, { status: 400 }));
      const user = userEvent.setup();
      renderAdmin(adminBoot, at);
      expect(await screen.findByText("None: the project can't create units.")).toBeInTheDocument();
      await user.click(screen.getByRole("button", { name: "Edit" }));
      await user.type(screen.getByRole("textbox", { name: "Key prefix" }), "WEB");
      await user.click(screen.getByRole("button", { name: "Save" }));
      expect(await screen.findByText("Project web's units have keys with it")).toBeInTheDocument();
      expect(screen.getByRole("button", { name: "Save" })).toBeDisabled();
    });
  });

  describe("cut over", () => {
    const tracker = { name: "linear COV", units: 812, open: 64 };
    // cutting answers acme with its tracker and records each cutover, answered by answer.
    const cutting = (answer: (b: ProjectWorkSave) => Response) => {
      tree();
      const sent: ProjectWorkSave[] = [];
      server.use(
        http.get("/app/admin/api/projects/acme", () => HttpResponse.json(project({ tracker }))),
        http.post("/app/admin/api/projects/acme/work/cutover", async ({ request }) => {
          const body = await request.json() as ProjectWorkSave;
          sent.push(body);
          return answer(body);
        }),
      );
      return sent;
    };

    describe("on a branch", () => {
      beforeEach(() => setBranch("jam/test"));

      it("cuts over after a confirm that names the tracker", async () => {
        const sent = cutting((b) => HttpResponse.json(project({ keyPrefix: b.keyPrefix, nextKey: b.keyPrefix + "-1" })));
        const user = userEvent.setup();
        renderAdmin(adminBoot, at);
        expect(await screen.findByText("linear COV")).toBeInTheDocument();
        expect(screen.getByText("812 units, 64 open")).toBeInTheDocument();
        expect(screen.getByRole("button", { name: "Cut over" })).toBeDisabled(); // no prefix yet
        await user.type(screen.getByRole("textbox", { name: "Cutover key prefix" }), "cov");
        await user.click(screen.getByRole("button", { name: "Cut over" }));
        const dialog = await screen.findByRole("dialog");
        expect(within(dialog).getByText(/Cut acme over from linear COV\? New units are COV-<n>/)).toBeInTheDocument();
        expect(sent).toEqual([]);
        await user.click(within(dialog).getByRole("button", { name: "Cut over" }));
        await waitFor(() => expect(sent).toEqual([{ keyPrefix: "COV" }]));
        // The answer names no tracker: the card goes, the prefix shows.
        expect(await screen.findByText("COV-1")).toBeInTheDocument();
        expect(screen.queryByText("linear COV")).toBeNull();
      });

      it("cancels without a write", async () => {
        const sent = cutting((b) => HttpResponse.json(project(b)));
        const user = userEvent.setup();
        renderAdmin(adminBoot, at);
        await user.type(await screen.findByRole("textbox", { name: "Cutover key prefix" }), "COV");
        await user.click(screen.getByRole("button", { name: "Cut over" }));
        await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Cancel" }));
        await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
        expect(sent).toEqual([]);
        expect(screen.getByText("linear COV")).toBeInTheDocument();
      });

      it("shows a refusal at the key prefix", async () => {
        cutting(() => HttpResponse.json({ error: "work.key-prefix: project web's units have keys WEB-<n>", code: "bad_request",
          errors: [{ field: "keyPrefix", message: "project web's units have keys with it" }] }, { status: 400 }));
        const user = userEvent.setup();
        renderAdmin(adminBoot, at);
        await user.type(await screen.findByRole("textbox", { name: "Cutover key prefix" }), "WEB");
        await user.click(screen.getByRole("button", { name: "Cut over" }));
        await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Cut over" }));
        expect(await screen.findByText("Project web's units have keys with it")).toBeInTheDocument();
        expect(screen.getByRole("button", { name: "Cut over" })).toBeDisabled();
        expect(screen.getByText("linear COV")).toBeInTheDocument();
      });
    });

    it("shows the tracker but offers no Cut over off a branch", async () => {
      cutting((b) => HttpResponse.json(project(b)));
      renderAdmin(adminBoot, at);
      expect(await screen.findByText("812 units, 64 open")).toBeInTheDocument();
      expect(screen.queryByRole("button", { name: "Cut over" })).toBeNull();
      expect(screen.queryByRole("textbox", { name: "Cutover key prefix" })).toBeNull();
    });
  });

  it("offers no Edit off a branch", async () => {
    serving("COV", (b) => HttpResponse.json(project(b)));
    renderAdmin(adminBoot, at);
    expect(await screen.findByText("COV-42")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Edit" })).toBeNull();
  });
});
