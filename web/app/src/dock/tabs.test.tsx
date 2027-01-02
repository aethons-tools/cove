import { beforeEach, describe, expect, it, vi } from "vitest";
import { act, cleanup, render, waitFor, within } from "@testing-library/react";
import { MantineProvider } from "@mantine/core";
import { useEffect } from "react";
import { http, HttpResponse } from "msw";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider, useLocation } from "react-router";
import type { Conversation, SessionHead } from "../api/types";
import { BootContext } from "../BootContext";
import { serveTree } from "../books/tree/serve";
import { boot } from "../test/render";
import { server } from "../test/server";
import { theme } from "../theme";
import { DockRoute } from "./DockRoute";
import { Stage, StageProvider, useStage, type StageValue } from "./Stage";

// A stage tab's title and its key: these tests are the tab's header's and
// the address's, so the parts are placeholders. The conversation's reads
// the conversation, as the real one does.
vi.mock("../rail/parts", async () => {
  const { useConversation } = await import("../conversation/useConversation");
  return {
    ConversationPart: ({ param }: { param: string }) => { useConversation(param); return <div>Conversation · {param}</div>; },
    SessionStatusPart: () => null,
  };
});
vi.mock("../session/parts", () => ({ ActivityPart: () => null, ThinkingPart: () => null, TimelinePart: () => null, PreviewsPart: () => null, ArtifactsPart: () => null }));
vi.mock("../work/parts", () => ({ ItemPart: () => null, BooksPart: () => null, LogPart: () => null, WorkDetailsPart: () => null, WorkSpecPart: () => null }));
vi.mock("../panes/BookPane", () => ({ BookPane: () => null }));

const FULL = "chn_01m4bc9ffp1qfb6n7etm099k4k";

const conv = (label: string): Conversation => ({
  channelId: FULL, short_channelId: "chn_aa0042", label, kind: "room", project: "jam", phase: "live", needsYou: false, sendTo: FULL, finished: "",
  messages: [], lastSeq: 0, earlier: false, sessionIds: [], sessions: [], canJoin: false, canLeave: false, callIn: [], openAsks: [], session: "", newBoard: false,
});
const head = { id: "ses_01m4bc9ffp1qfb6n7etm099k4m", short_id: "ses_aa0003", label: "j.editor" } as SessionHead;

let stage: StageValue;
let where = "";
function Grab() {
  const s = useStage();
  const l = useLocation();
  useEffect(() => { stage = s; where = l.pathname + l.search; });
  return null;
}

let conversations: string[] = [];
let label = "ops";

beforeEach(() => {
  localStorage.clear();
  conversations = [];
  label = "ops";
  serveTree();
  server.use(
    http.get("/app/user/api/projects/:p/status", () => HttpResponse.json({ error: "no board" }, { status: 404 })),
    http.get("/app/user/api/conversations/:c", ({ params }) => {
      conversations.push(params.c as string);
      return params.c === FULL || params.c === "chn_aa0042" ? HttpResponse.json(conv(label)) : HttpResponse.json({ error: "not found" }, { status: 404 });
    }),
    http.get("/app/user/api/sessions/:s", ({ params }) =>
      (params.s === head.id || params.s === head.short_id ? HttpResponse.json(head) : HttpResponse.json({ error: "not found" }, { status: 404 }))),
  );
});

const mount = (at = "/app/user/") => {
  const router = createMemoryRouter([{
    path: "*",
    element: (
      <StageProvider home="jam">
        <DockRoute home="jam" />
        <Grab />
        <div style={{ width: 1200, height: 800 }}><Stage /></div>
      </StageProvider>
    ),
  }], { initialEntries: [at] });
  render(
    <MantineProvider theme={theme} env="test">
      <QueryClientProvider client={new QueryClient({ defaultOptions: { queries: { retry: false } } })}>
        <BootContext value={boot}><RouterProvider router={router} /></BootContext>
      </QueryClientProvider>
    </MantineProvider>,
  );
  return router;
};

const api = () => stage.api!;
const ids = () => api().panels.map((p) => p.id).sort();
const title = (id: string) => api().getPanel(id)?.title;
const ready = () => waitFor(() => expect(stage?.api).toBeTruthy());

describe("a stage tab's title", () => {
  it("is the conversation's name, its id until the name loads", async () => {
    mount();
    await ready();
    act(() => stage.open("conversation", FULL));
    expect(title(`conversation:${FULL}`)).toBe(FULL);
    await waitFor(() => expect(title(`conversation:${FULL}`)).toBe("ops"));
    expect(within(api().getPanel(`conversation:${FULL}`)!.view.tab.element).getByText("ops")).toBeInTheDocument();
    // The header and the conversation share one request.
    expect(conversations).toEqual([FULL]);
  });

  it("is the session's name", async () => {
    mount();
    await ready();
    act(() => stage.open("session", head.id));
    await waitFor(() => expect(title(`session:${head.id}`)).toBe("j.editor"));
  });

  it("is the book's name, and for a tab of no book, the name of the book it shows", async () => {
    mount();
    await ready();
    act(() => stage.open("book", "jam/architecture"));
    await waitFor(() => expect(title("book:jam/architecture")).toBe("Architecture"));
    act(() => stage.open("book", "jam"));
    expect(title("book:jam")).toBe("jam");
    act(() => api().getPanel("book:jam")!.api.updateParameters({ book: "help" }));
    await waitFor(() => expect(title("book:jam")).toBe("Jam manual"));
  });

  it("stays the id when the thing doesn't load", async () => {
    mount();
    await ready();
    act(() => stage.open("conversation", "chn_gone"));
    await waitFor(() => expect(conversations).toContain("chn_gone"));
    await new Promise((r) => setTimeout(r, 20));
    expect(title("conversation:chn_gone")).toBe("chn_gone");
  });
});

describe("a stage tab's key", () => {
  it("is the full id: a short id's route opens the tab of its full id", async () => {
    mount("/app/user/c/chn_aa0042");
    await ready();
    await waitFor(() => expect(ids()).toEqual([`conversation:${FULL}`, "map:jam"]));
    expect(where).toBe("/app/user/c/chn_aa0042");
  });

  it("is the full id: a short id's link focuses the tab already open", async () => {
    const router = mount();
    await ready();
    act(() => stage.open("conversation", FULL));
    act(() => stage.open("work", "COV-1"));
    await waitFor(() => expect(where).toBe("/app/user/work/COV-1"));
    await act(() => router.navigate("/app/user/c/chn_aa0042?tab=thinking"));
    await waitFor(() => expect(api().activePanel?.id).toBe(`conversation:${FULL}`));
    expect(ids()).toEqual([`conversation:${FULL}`, "map:jam", "work:COV-1"]);
    // The address names the tab in front already: the stage leaves it.
    expect(where).toBe("/app/user/c/chn_aa0042?tab=thinking");
  });

  it("is the full id for a session's short id too", async () => {
    const router = mount();
    await ready();
    act(() => stage.open("session", head.id));
    await waitFor(() => expect(where).toBe(`/app/user/s/${head.id}`));
    await act(() => router.navigate("/app/user/s/ses_aa0003"));
    await waitFor(() => expect(api().activePanel?.id).toBe(`session:${head.id}`));
    expect(ids()).toEqual(["map:jam", `session:${head.id}`]);
  });

  it("is the short id as written in a layout saved before: a short id's link focuses that tab", async () => {
    const router = mount();
    await ready();
    act(() => stage.open("conversation", "chn_aa0042"));
    act(() => api().getPanel("conversation:chn_aa0042")!.api.updateParameters({ pinned: true }));
    act(() => stage.open("work", "COV-1"));
    await waitFor(() => expect(where).toBe("/app/user/work/COV-1"));
    await act(() => router.navigate("/app/user/c/chn_aa0042?tab=thinking"));
    await waitFor(() => expect(api().activePanel?.id).toBe("conversation:chn_aa0042"));
    await new Promise((r) => setTimeout(r, 20));
    expect(ids()).toEqual(["conversation:chn_aa0042", "map:jam", "work:COV-1"]);
    // The address names the tab in front as written: the stage leaves it.
    expect(where).toBe("/app/user/c/chn_aa0042?tab=thinking");
  });

  it("is the short id as written in a layout saved before, on a reload too", async () => {
    mount();
    await ready();
    act(() => stage.open("session", "ses_aa0003"));
    act(() => stage.open("work", "COV-1"));
    await waitFor(() => expect(where).toBe("/app/user/work/COV-1"));
    // The layout as saved, drawn again at the session's short-id route.
    await new Promise((r) => setTimeout(r, 600));
    cleanup();
    mount("/app/user/s/ses_aa0003");
    await ready();
    await waitFor(() => expect(api().activePanel?.id).toBe("session:ses_aa0003"));
    await new Promise((r) => setTimeout(r, 20));
    expect(ids()).toEqual(["map:jam", "session:ses_aa0003", "work:COV-1"]);
  });

  it("is the short id as written when it doesn't resolve", async () => {
    mount("/app/user/c/chn_aa0099");
    await ready();
    await waitFor(() => expect(ids()).toEqual(["conversation:chn_aa0099", "map:jam"]));
  });
});
