import { describe, expect, it, vi } from "vitest";
import { ApiError, SignedOutError } from "../src/api";
import {
  openSession,
  pickSession,
  remoteUri,
  studioFileName,
  studioWindowJam,
  studioWorkspace,
  studioFromAuthority,
  webUrl,
  windowAuthority,
} from "../src/open";
import type { OpenDeps, Ui } from "../src/open";
import { editorFor } from "../src/editor";

const ID = "ses_0abcdefghjkmnpqrstvwxyz012";
const URL_ = "https://jam.example.com";
const STUDIO = `file:///gs/studios/${studioFileName(ID)}`;

function fake(over: { head?: unknown; headErr?: Error; sshErr?: Error; remote?: boolean; global?: unknown; backend?: unknown; rail?: unknown; scheme?: string } = {}) {
  const mem = new Set<string>();
  const files = new Map<string, string>();
  const state = { global: over.global as unknown, backend: over.backend as unknown };
  const titles: string[] = [];
  const steps: string[] = [];
  const logs: string[] = [];
  const order: string[] = [];
  const answers: Record<string, string | undefined> = {};
  const ui = {
    error: vi.fn(async (_m: string, ..._a: string[]) => answers.error),
    info: vi.fn(async (_m: string, ..._a: string[]) => answers.info),
    pick: vi.fn(async (items: { label: string }[], _p: string) => items[0]),
    openExternal: vi.fn(async () => {}),
    openFolder: vi.fn(async (u: string) => void order.push(`open ${u}`)),
    writeStudioFile: vi.fn(async (name: string, text: string) => {
      files.set(name, text);
      return `file:///gs/studios/${name}`;
    }),
    hasRemoteSsh: vi.fn(() => over.remote ?? true),
    installRemoteSsh: vi.fn(async () => {}),
    getGlobal: vi.fn((_s: string, k: string) => (k === "connectionBackend" ? state.backend : state.global)),
    setGlobal: vi.fn(async (_s: string, k: string, v: unknown) => {
      if (k === "connectionBackend") state.backend = v;
      else state.global = v;
    }),
    remembered: vi.fn((k: string) => mem.has(k)),
    remember: vi.fn(async (k: string) => { mem.add(k); }),
    windowAuthority: vi.fn(() => undefined),
    progress: vi.fn(async (title: string, work: (step: (m: string) => void) => Promise<unknown>) => {
      titles.push(title);
      return work((m) => steps.push(m));
    }),
  } as unknown as Ui & { [K in keyof Ui]: ReturnType<typeof vi.fn> };
  const api = {
    sessionHead: vi.fn(async () => {
      if (over.headErr) throw over.headErr;
      return over.head ?? { id: ID, label: "Ada", channel: "chn_1", ssh: "jam ssh x" };
    }),
    rail: vi.fn(async () => over.rail),
  };
  const signedIn = vi.fn(async (jam: string) => ({ api: api as never, url: jam }));
  const remember = vi.fn(async (_id: string, _jam: string) => {});
  const ssh = vi.fn(async (_a: unknown, _jam: string, s: string) => {
    order.push("ssh");
    if (over.sshErr) throw over.sshErr;
    return { alias: `jam-${s}`, owner: "extension" as const };
  });
  const d: OpenDeps = { ui, editor: editorFor(over.scheme ?? "vscode"), signedIn, remember, ssh: ssh as never, log: (m) => void logs.push(m) };
  return { d, ui, api, signedIn, remember, ssh, answers, titles, steps, logs, order, files };
}

const BAD_IDS = ["ses_x", "ses_0abcdefghjkmnpqrstvwxyz012%0AHost", "../../x", "ses_0ABCDEFGHJKMNPQRSTVWXYZ012", ""];

describe("openSession", () => {
  it("checks the session, sets up SSH, then opens its studio window in a new window", async () => {
    const f = fake({ global: "always" });
    await openSession(f.d, URL_, ID);
    expect(f.titles).toEqual([`Jam: opening ${ID}…`]);
    expect(f.steps).toEqual(["checking the session", "setting up SSH for Ada", "opening the window"]);
    expect(f.order).toEqual(["ssh", `open ${STUDIO}`]);
    expect(f.ui.openFolder).toHaveBeenCalledTimes(1);
    expect(f.ui.openFolder).toHaveBeenCalledWith(STUDIO);
    expect(f.ssh).toHaveBeenCalledWith(f.api, URL_, ID);
    expect(f.signedIn).toHaveBeenCalledWith(URL_);
    expect(f.remember).toHaveBeenCalledWith(ID, URL_);
    expect(f.logs).toEqual([
      `[${ID}] checking the session`,
      `[${ID}] session found: Ada`,
      `[${ID}] setting up SSH for Ada`,
      `[${ID}] ssh ready: alias jam-${ID}`,
      `[${ID}] opening the window`,
      `[${ID}] openFolder ${STUDIO}`,
      `[${ID}] openFolder returned`,
    ]);
  });

  it("can't SSH: error with the web app, no ssh, no window", async () => {
    const f = fake({ head: { id: ID, label: "Ada", channel: "chn_1", ssh: "" } });
    f.answers.error = "Open in the web app";
    await openSession(f.d, URL_, ID);
    expect(f.ui.error).toHaveBeenCalledWith("You can't SSH into Ada's studio (ask an operator to share it).", "Open in the web app");
    expect(f.ui.openExternal).toHaveBeenCalledWith(`${URL_}/app/user/c/chn_1`);
    expect(f.ssh).not.toHaveBeenCalled();
    expect(f.ui.openFolder).not.toHaveBeenCalled();
  });

  it("a studio that isn't running (409) shows the cert message and opens nothing", async () => {
    const f = fake({ sshErr: new ApiError("x", 409, "") });
    await openSession(f.d, URL_, ID);
    expect(f.ui.error).toHaveBeenCalledWith(`studio ${ID} is not running`);
    expect(f.ui.openFolder).not.toHaveBeenCalled();
  });

  it("not signed in runs sign-in first", async () => {
    const f = fake({ global: "always" });
    await openSession(f.d, URL_, ID);
    expect(f.signedIn).toHaveBeenCalledTimes(1);
    expect(f.signedIn.mock.invocationCallOrder[0]!).toBeLessThan(f.ui.openFolder.mock.invocationCallOrder[0]!);
  });

  it.each(BAD_IDS)("bad id %j is refused before any call", async (id) => {
    const f = fake();
    await openSession(f.d, URL_, id);
    expect(f.ui.error).toHaveBeenCalledWith("That isn't a Jam session link.");
    expect(f.signedIn).not.toHaveBeenCalled();
    expect(f.api.sessionHead).not.toHaveBeenCalled();
    expect(f.ssh).not.toHaveBeenCalled();
    expect(f.ui.openFolder).not.toHaveBeenCalled();
  });

  it("404 offers the web app root and opens nothing", async () => {
    const f = fake({ headErr: new ApiError("nope", 404, "not_found") });
    f.answers.error = "Open in the web app";
    await openSession(f.d, URL_, ID);
    expect(f.ui.error).toHaveBeenCalledWith("No such session, or you can't see it.", "Open in the web app");
    expect(f.ui.openExternal).toHaveBeenCalledWith("https://jam.example.com/app/user/");
    expect(f.ui.openFolder).not.toHaveBeenCalled();
    expect(f.logs).toContain(`[${ID}] stopped: No such session, or you can't see it.`);
  });

  it("a 401 propagates as SignedOutError", async () => {
    const f = fake({ headErr: new SignedOutError() });
    await expect(openSession(f.d, URL_, ID)).rejects.toBeInstanceOf(SignedOutError);
    expect(f.ui.openFolder).not.toHaveBeenCalled();
  });

  it("logs and rethrows an unexpected error", async () => {
    const f = fake({ headErr: new Error("net down") });
    await expect(openSession(f.d, URL_, ID)).rejects.toThrow("net down");
    expect(f.logs).toContain(`[${ID}] error: net down`);
  });

  it("a SignedOutError from ssh propagates and is not shown", async () => {
    const f = fake({ sshErr: new SignedOutError() });
    await expect(openSession(f.d, URL_, ID)).rejects.toBeInstanceOf(SignedOutError);
    expect(f.ui.error).not.toHaveBeenCalled();
    expect(f.ui.openFolder).not.toHaveBeenCalled();
  });

  it("missing Remote-SSH offers Install and opens nothing", async () => {
    const f = fake({ remote: false });
    f.answers.error = "Install";
    await openSession(f.d, URL_, ID);
    expect(f.ui.error).toHaveBeenCalledWith("Connecting to a studio needs Microsoft's Remote - SSH extension.", "Install");
    expect(f.ui.installRemoteSsh).toHaveBeenCalled();
    expect(f.ui.openFolder).not.toHaveBeenCalled();
    expect(f.ssh).not.toHaveBeenCalled();
  });

  it("in VSCodium, missing Open Remote - SSH offers Install", async () => {
    const f = fake({ remote: false, scheme: "vscodium" });
    await openSession(f.d, URL_, ID);
    expect(f.ui.error).toHaveBeenCalledWith("Connecting to a studio needs jeanp413's Open Remote - SSH extension.", "Install");
  });

  it("ssh error is shown and logged, and opens nothing", async () => {
    const f = fake({ sshErr: new Error("The jam CLI was not found.") });
    await openSession(f.d, URL_, ID);
    expect(f.ui.error).toHaveBeenCalledWith("The jam CLI was not found.");
    expect(f.logs).toContain(`[${ID}] stopped: The jam CLI was not found.`);
    expect(f.ui.openFolder).not.toHaveBeenCalled();
  });

  it("a non-401 ApiError from ssh gets the cert message", async () => {
    const f = fake({ sshErr: new ApiError("x", 409, "") });
    await openSession(f.d, URL_, ID);
    expect(f.ui.error).toHaveBeenCalledWith(`studio ${ID} is not running`);
  });

  it("asks about localServerDownload once; Set it writes always globally", async () => {
    const f = fake({ global: "auto" });
    f.answers.info = "Set it";
    await openSession(f.d, URL_, ID);
    expect(f.ui.info).toHaveBeenCalledWith(
      "Jam studios can't download VS Code Server themselves. Set Remote-SSH's localServerDownload to 'always'?",
      "Set it",
      "Not now",
    );
    expect(f.ui.setGlobal).toHaveBeenCalledWith("remote.SSH", "localServerDownload", "always");
    expect(f.ui.remember).toHaveBeenCalledWith("jam.askedLocalServerDownload");
    expect(f.ui.openFolder).toHaveBeenCalledTimes(1);
    f.ui.getGlobal.mockReturnValue("auto");
    f.ui.info.mockClear();
    await openSession(f.d, URL_, ID);
    expect(f.ui.info).not.toHaveBeenCalled();
    expect(f.ui.openFolder).toHaveBeenCalledTimes(2);
  });

  it("in VSCodium, asks about localServerDownload too", async () => {
    const f = fake({ global: "auto", backend: "native", scheme: "vscodium" });
    f.answers.info = "Set it";
    await openSession(f.d, URL_, ID);
    expect(f.ui.info).toHaveBeenCalledTimes(1);
    expect(f.ui.setGlobal).toHaveBeenCalledWith("remote.SSH", "localServerDownload", "always");
    expect(f.ui.openFolder).toHaveBeenCalledWith(STUDIO);
  });

  const BACKEND_Q =
    "Jam studios accept only Jam-signed certificates, which need the local ssh client. Set Remote-SSH's connectionBackend to 'native'?";

  it("in VSCodium, asks about connectionBackend once; Set it writes native globally", async () => {
    const f = fake({ global: "always", scheme: "vscodium" });
    f.answers.info = "Set it";
    await openSession(f.d, URL_, ID);
    expect(f.ui.info).toHaveBeenCalledTimes(1);
    expect(f.ui.info).toHaveBeenCalledWith(BACKEND_Q, "Set it", "Not now");
    expect(f.ui.setGlobal).toHaveBeenCalledWith("remote.SSH", "connectionBackend", "native");
    expect(f.ui.remember).toHaveBeenCalledWith("jam.askedConnectionBackend");
    expect(f.logs).toContain(`[${ID}] connectionBackend answer: Set it`);
    expect(f.ui.openFolder).toHaveBeenCalledTimes(1);
    f.ui.getGlobal.mockImplementation((_s: string, k: string) => (k === "connectionBackend" ? "ssh2" : "always"));
    f.ui.info.mockClear();
    await openSession(f.d, URL_, ID);
    expect(f.ui.info).not.toHaveBeenCalled();
    expect(f.ui.openFolder).toHaveBeenCalledTimes(2);
  });

  it("in VSCodium, Not now about connectionBackend still opens and is remembered", async () => {
    const f = fake({ global: "always", backend: "ssh2", scheme: "vscodium" });
    f.answers.info = "Not now";
    await openSession(f.d, URL_, ID);
    expect(f.ui.info).toHaveBeenCalledWith(BACKEND_Q, "Set it", "Not now");
    expect(f.ui.setGlobal).not.toHaveBeenCalled();
    expect(f.ui.remember).toHaveBeenCalledWith("jam.askedConnectionBackend");
    expect(f.logs).toContain(`[${ID}] connectionBackend answer: Not now`);
    expect(f.ui.openFolder).toHaveBeenCalledWith(STUDIO);
  });

  it("in VSCodium, doesn't ask about connectionBackend when it's native", async () => {
    const f = fake({ global: "always", backend: "native", scheme: "vscodium" });
    await openSession(f.d, URL_, ID);
    expect(f.ui.info).not.toHaveBeenCalled();
    expect(f.ui.openFolder).toHaveBeenCalledWith(STUDIO);
  });

  it("in VS Code, never asks about connectionBackend", async () => {
    const f = fake({ global: "always", backend: "ssh2" });
    await openSession(f.d, URL_, ID);
    expect(f.ui.info).not.toHaveBeenCalled();
    expect(f.ui.setGlobal).not.toHaveBeenCalled();
    expect(f.ui.openFolder).toHaveBeenCalledWith(STUDIO);
  });

  it("Not now still opens and is remembered", async () => {
    const f = fake({ global: "auto" });
    f.answers.info = "Not now";
    await openSession(f.d, URL_, ID);
    expect(f.ui.setGlobal).not.toHaveBeenCalled();
    expect(f.ui.remember).toHaveBeenCalled();
    expect(f.ui.openFolder).toHaveBeenCalledTimes(1);
  });

  it("never asks when the value is already always", async () => {
    const f = fake({ global: "always" });
    await openSession(f.d, URL_, ID);
    expect(f.ui.info).not.toHaveBeenCalled();
  });
});

describe("studio workspace files", () => {
  const COLOR = "#aa3f4e";
  it("opens the remote folder, named for the session, title bar in the session's color", () => {
    const w = JSON.parse(studioWorkspace(ID, COLOR, "spider"));
    expect(w.folders).toEqual([{ uri: remoteUri(ID), name: "spider" }]);
    expect(w.remoteAuthority).toBe(`ssh-remote+jam-${ID}`);
    expect(w.settings).toEqual({
      "window.title": "${dirty}${activeEditorShort}${separator}spider${separator}${appName}",
      "workbench.colorCustomizations": {
        "titleBar.activeBackground": COLOR, "titleBar.activeForeground": "#ffffff",
        "titleBar.inactiveBackground": `${COLOR}99`, "titleBar.inactiveForeground": "#ffffffaa",
      },
    });
    expect(studioWorkspace(ID, COLOR).endsWith("}\n")).toBe(true);
  });
  it.each([[""], ["red"], ["#AA3F4E;x"]])("no color (%j): no title-bar colors, still the title", (c) => {
    const w = JSON.parse(studioWorkspace(ID, c, "spider"));
    expect(w.settings).not.toHaveProperty("workbench.colorCustomizations");
    expect(w.settings["window.title"]).toContain("spider");
  });
  it.each([["", ID], ["  ", ID], ["a  b\nc", "a b c"], ["${env:HOME}", "{env:HOME}"]])("label %j names it %j", (label, name) => {
    const w = JSON.parse(studioWorkspace(ID, COLOR, label));
    expect(w.folders[0].name).toBe(name);
    expect(w.settings["window.title"]).toBe(`\${dirty}\${activeEditorShort}\${separator}${name}\${separator}\${appName}`);
  });
  it("openSession writes the session's file with its color and name", async () => {
    const f = fake({ global: "always", head: { id: ID, label: "Ada", channel: "chn_1", ssh: "jam ssh x", color: COLOR } });
    await openSession(f.d, URL_, ID);
    expect(f.files.get(studioFileName(ID))).toBe(studioWorkspace(ID, COLOR, "Ada"));
    expect(f.ui.openFolder).toHaveBeenCalledWith(STUDIO);
  });
});

describe("studioWindowJam", () => {
  const A = "https://a.example";
  const B = "https://b.example";
  it("is the recorded Jam while it is listed, else the default", () => {
    expect(studioWindowJam([A, B], B)).toBe(B);
    expect(studioWindowJam([A, B], undefined)).toBe(A);
    expect(studioWindowJam([A], B)).toBe(A);
    expect(studioWindowJam([], undefined)).toBeUndefined();
  });
});

const agent = (session: string, name: string, ssh: boolean, over: Record<string, unknown> = {}) => ({
  session, project: "p", ssh, card: { session, name, mission: "m" }, ...over,
});
const OTHER = "ses_1abcdefghjkmnpqrstvwxyz012";

describe("pickSession", () => {
  it("lists the rail's sessions you may SSH into, and opens the one picked in that Jam", async () => {
    const rail = { me: [], work: [], agents: [agent(OTHER, "B", false), agent(ID, "A", true), agent("ses_2abcdefghjkmnpqrstvwxyz012", "", true, { project: "" })], history: [], unreadTotal: 0 };
    const f = fake({ rail, global: "always" });
    await pickSession(f.d, URL_);
    expect(f.signedIn).toHaveBeenCalledWith(URL_);
    const items = f.ui.pick.mock.calls[0]![0] as { label: string; description?: string; detail?: string; session: string }[];
    expect(items).toEqual([
      { label: "A", description: "p", detail: "m", session: ID },
      { label: "ses_2abcdefghjkmnpqrstvwxyz012", detail: "m", session: "ses_2abcdefghjkmnpqrstvwxyz012" },
    ]);
    expect(f.ui.openFolder).toHaveBeenCalledWith(STUDIO);
  });

  it("with none to SSH into says so and picks nothing", async () => {
    const f = fake({ rail: { me: [], work: [], agents: [agent(OTHER, "B", false)], history: [], unreadTotal: 0 } });
    await pickSession(f.d, URL_);
    expect(f.ui.info).toHaveBeenCalledWith("No live session you can SSH into.");
    expect(f.ui.pick).not.toHaveBeenCalled();
  });

  it("a picked session that is not a valid id is refused", async () => {
    const f = fake({ rail: { me: [], work: [], agents: [agent("ses_x\nHost *", "X", true)], history: [], unreadTotal: 0 } });
    await pickSession(f.d, URL_);
    expect(f.ssh).not.toHaveBeenCalled();
    expect(f.ui.openFolder).not.toHaveBeenCalled();
  });
});

describe("helpers", () => {
  const hex = (o: unknown) => Buffer.from(typeof o === "string" ? o : JSON.stringify(o)).toString("hex");
  it.each([
    [`ssh-remote+jam-${ID}`, ID],
    [`ssh-remote+${hex({ hostName: `jam-${ID}` })}`, ID],
    [`ssh-remote+${hex({ hostName: `jam-${ID}`, user: "agent" })}`, ID],
    ["ssh-remote+other", undefined],
    ["wsl+Ubuntu", undefined],
    ["dev-container+abc", undefined],
    [`ssh-remote+${hex("{not json")}`, undefined],
    [`ssh-remote+${hex({ hostName: "other" })}`, undefined],
    ["ssh-remote+jam-ses_x", undefined],
    [undefined, undefined],
  ])("studioFromAuthority(%j)", (a, want) => {
    expect(studioFromAuthority(a)).toBe(want);
  });
  it("windowAuthority", () => {
    const r = (authority: string) => ({ scheme: "vscode-remote", authority });
    expect(windowAuthority({ workspaceFolders: [{ uri: r("ssh-remote+x") }] })).toBe("ssh-remote+x");
    expect(windowAuthority({ workspaceFolders: [{ uri: { scheme: "file", authority: "" } }] })).toBeUndefined();
    expect(windowAuthority({ workspaceFile: r("ssh-remote+y") })).toBe("ssh-remote+y");
    expect(windowAuthority({})).toBeUndefined();
  });
  it("webUrl", () => {
    expect(webUrl(URL_, "chn_1")).toBe(`${URL_}/app/user/c/chn_1`);
    expect(webUrl(URL_, "a b")).toBe(`${URL_}/app/user/c/a%20b`);
    expect(webUrl(URL_, "")).toBe(`${URL_}/app/user/`);
  });
});
