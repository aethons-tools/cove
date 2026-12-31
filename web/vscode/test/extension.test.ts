import { mkdir, mkdtemp, readFile, stat, writeFile } from "node:fs/promises";
import { tmpdir } from "node:os";
import * as path from "node:path";
import { describe, expect, it, vi } from "vitest";
import * as vscode from "vscode";
import { activate } from "../src/extension";
import { fakeContext, mock } from "./vscode";

const JAM = "https://jam.example.com";
const B = "https://b.example";
const SES = "ses_0abcdefghjkmnpqrstvwxyz012";
const OTHER = "ses_1abcdefghjkmnpqrstvwxyz012";
const CHN = "chn_0abcdefghjkmnpqrstvwxyz012";
const openFolderCalls = () => vi.mocked(vscode.commands.executeCommand).mock.calls.filter((c) => c[0] === "vscode.openFolder");
const storedAt = (url: string, token: string) => JSON.stringify({ url, token, user: "u", expiresAt: "x" });
const stored = (token: string) => storedAt(JAM, token);
const hosts = (spy: { mock: { calls: unknown[][] } }) => spy.mock.calls.map((c) => new URL(String(c[0])).host);
type Call = { method: string; host: string; path: string; auth: string };
// jamFetch answers like a Jam where the token "t" is revoked and "t2" is good.
function jamFetch(calls: Call[] = []) {
  return vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const u = new URL(String(input));
    const auth = ((init?.headers ?? {}) as Record<string, string>).Authorization ?? "";
    calls.push({ method: init?.method ?? "GET", host: u.host, path: u.pathname, auth });
    if (u.pathname === "/app/auth/app-token/exchange") return Response.json({ token: "t2", user: "u", expires_at: "x" });
    if (auth === "Bearer t") return new Response("", { status: 401 });
    if (u.pathname === `/app/user/api/sessions/${SES}`) return Response.json({ label: "alpha", channel: CHN, ssh: "ssh x" });
    if (u.pathname.startsWith("/app/user/api/sessions/")) return Response.json({ error: "no such session", code: "not_found" }, { status: 404 });
    if (u.pathname === "/app/user/api/rail") {
      const agent = (session: string, name: string, ssh: boolean) => ({ session, project: "p", ssh, card: { session, name, mission: "m" } });
      return Response.json({ me: [], work: [], agents: [agent(SES, "alpha", true), agent(OTHER, "beta", false)], history: [], unreadTotal: 0 });
    }
    return Response.json({});
  });
}

// sshHome makes ensureSsh find a hand-written Host block, so it succeeds with no CLI.
const sshHome = async () => {
  const home = await mkdtemp(path.join(tmpdir(), "jamext-"));
  await mkdir(path.join(home, ".ssh"));
  await writeFile(path.join(home, ".ssh", "config"), `Host jam-${SES}\n  HostName x\n`);
  vi.stubEnv("HOME", home);
  vi.stubEnv("XDG_CONFIG_HOME", home);
  return home;
};
// withRemoteSsh runs fn with Remote-SSH installed and localServerDownload set.
async function withRemoteSsh(fn: () => Promise<void>): Promise<void> {
  const getExt = vi.mocked(vscode.extensions.getExtension);
  getExt.mockImplementation(() => ({}) as vscode.Extension<unknown>);
  mock.config["remote.SSH.localServerDownload"] = "always";
  try {
    await fn();
  } finally {
    getExt.mockImplementation(() => undefined);
    vi.unstubAllEnvs();
  }
}

describe("activate", () => {
  it("registers the four commands and the URI handler, and nothing else", () => {
    mock.reset();
    activate(fakeContext());
    expect(vscode.commands.registerCommand).toHaveBeenCalledTimes(4);
    expect([...mock.commands.keys()].sort()).toEqual(["jam.forgetHostKey", "jam.openSession", "jam.signIn", "jam.signOut"]);
    expect(vscode.window.registerUriHandler).toHaveBeenCalledTimes(1);
    expect(vscode.commands.executeCommand).not.toHaveBeenCalledWith("setContext", expect.anything(), expect.anything());
  });

  it("makes no request while signed out", async () => {
    mock.reset();
    const spy = jamFetch();
    try {
      mock.config["jam.url"] = JAM;
      activate(fakeContext());
      await new Promise((r) => setTimeout(r, 20));
      expect(spy).not.toHaveBeenCalled();
    } finally {
      spy.mockRestore();
    }
  });
});

describe("sign in and out", () => {
  it("Sign In without jam.url shows the error", async () => {
    mock.reset();
    activate(fakeContext());
    await mock.commands.get("jam.signIn")!();
    expect(vscode.window.showErrorMessage).toHaveBeenCalledWith("Set jam.url to your Jam's address");
  });

  it("with one Jam, Sign In and Sign Out ask nothing", async () => {
    mock.reset();
    const home = await mkdtemp(path.join(tmpdir(), "jamext-"));
    vi.stubEnv("XDG_CONFIG_HOME", home);
    try {
      mock.config["jam.url"] = JAM;
      const ctx = fakeContext();
      ctx.secretValues.set("jam.session", stored("t2"));
      activate(ctx);
      await mock.commands.get("jam.signOut")!();
      expect(vscode.window.showQuickPick).not.toHaveBeenCalled();
      expect(ctx.secretValues.has("jam.session")).toBe(false);
    } finally {
      vi.unstubAllEnvs();
    }
  });

  it("with two Jams, Sign In and Sign Out ask which, and act on that one", async () => {
    mock.reset();
    const home = await mkdtemp(path.join(tmpdir(), "jamext-"));
    vi.stubEnv("XDG_CONFIG_HOME", home);
    try {
      mock.config["jam.url"] = JAM;
      mock.config["jam.urls"] = [B];
      const ctx = fakeContext();
      ctx.secretValues.set("jam.session", stored("t2"));
      ctx.secretValues.set(`jam.session:${B}`, storedAt(B, "t2"));
      activate(ctx);
      mock.pick = B;
      await mock.commands.get("jam.signOut")!();
      expect(vscode.window.showQuickPick).toHaveBeenCalledWith([JAM, B], { placeHolder: "Sign out of which Jam?" });
      expect(ctx.secretValues.has(`jam.session:${B}`)).toBe(false);
      expect(ctx.secretValues.has("jam.session")).toBe(true);

      mock.pick = B;
      // The sign-in waits for the browser's callback: only its start is checked.
      void mock.commands.get("jam.signIn")!();
      await vi.waitFor(() => expect(vscode.env.openExternal).toHaveBeenCalled());
      expect(vscode.window.showQuickPick).toHaveBeenLastCalledWith([JAM, B], { placeHolder: "Sign in to which Jam?" });
      const opened = String(vi.mocked(vscode.env.openExternal).mock.calls.at(-1)![0]);
      expect(opened.startsWith(`${B}/app/auth/app-token?`)).toBe(true);
    } finally {
      vi.unstubAllEnvs();
    }
  });

  it("dismissing the Jam pick does nothing", async () => {
    mock.reset();
    mock.config["jam.url"] = JAM;
    mock.config["jam.urls"] = [B];
    const ctx = fakeContext();
    ctx.secretValues.set("jam.session", stored("t2"));
    activate(ctx);
    mock.pick = undefined;
    await mock.commands.get("jam.signOut")!();
    expect(ctx.secretValues.has("jam.session")).toBe(true);
    expect(vscode.window.showErrorMessage).not.toHaveBeenCalled();
  });
});

describe("opening a session", () => {
  it("a crafted link is refused with no API call", async () => {
    mock.reset();
    const fetchSpy = vi.spyOn(globalThis, "fetch");
    activate(fakeContext());
    mock.config["jam.url"] = JAM;
    for (const path of ["/session/ses_x%0AHost%20*", "/session/../../x", "/other", "/hub", `/go/${CHN}`]) {
      mock.uriHandler!.handleUri({ path, query: "" });
    }
    await new Promise((r) => setTimeout(r, 10));
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(vscode.window.showWarningMessage).toHaveBeenCalledTimes(5);
    fetchSpy.mockRestore();
  });

  it("a link sets up SSH and opens the studio window in a new window, and records its Jam", async () => {
    mock.reset();
    await sshHome();
    const fetchSpy = jamFetch();
    await withRemoteSsh(async () => {
      mock.config["jam.url"] = JAM;
      const ctx = fakeContext();
      ctx.secretValues.set("jam.session", stored("t2"));
      activate(ctx);
      mock.uriHandler!.handleUri({ path: `/session/${SES}`, query: "" });
      await vi.waitFor(() => expect(openFolderCalls()).toHaveLength(1));
      expect(openFolderCalls()[0]).toEqual(["vscode.openFolder", expect.objectContaining({ fsPath: `${ctx.globalStorageUri.path}/studios/jam-${SES}.code-workspace` }), { forceNewWindow: true }]);
      expect(ctx.state.get(`jam.studioJam.${SES}`)).toBe(JAM);
      expect(mock.output.join("\n")).toContain(`[${SES}] ssh ready: alias jam-${SES}`);
      // \b: the log holds a random temp path (jamstore-XXXXXX), which may contain "t2".
      // \b misses a percent-encoded leak (token%3Dt2, %22t2%22), so check any %XX before t2 too.
      expect(mock.output.join("\n")).not.toMatch(/\bt2\b|Bearer/);
      expect(mock.output.join("\n")).not.toMatch(/%[0-9a-f]{2}t2(?![0-9a-z])/i);
    });
    fetchSpy.mockRestore();
  });

  it("the studio window opens from a file: URI even when global storage is vscode-userdata: (VSCodium)", async () => {
    mock.reset();
    await sshHome();
    const fetchSpy = jamFetch();
    await withRemoteSsh(async () => {
      mock.config["jam.url"] = JAM;
      const ctx = fakeContext();
      const dir = ctx.globalStorageUri.fsPath;
      (ctx as { globalStorageUri: unknown }).globalStorageUri = vscode.Uri.parse(`vscode-userdata://${dir}`);
      ctx.secretValues.set("jam.session", stored("t2"));
      activate(ctx);
      mock.uriHandler!.handleUri({ path: `/session/${SES}`, query: "" });
      await vi.waitFor(() => expect(openFolderCalls()).toHaveLength(1));
      expect(openFolderCalls()[0]).toEqual([
        "vscode.openFolder",
        expect.objectContaining({ scheme: "file", fsPath: `${dir}/studios/jam-${SES}.code-workspace` }),
        { forceNewWindow: true },
      ]);
    });
    fetchSpy.mockRestore();
  });

  it("a link naming a listed Jam opens through that Jam and records it", async () => {
    mock.reset();
    await sshHome();
    const fetchSpy = jamFetch();
    await withRemoteSsh(async () => {
      mock.config["jam.url"] = JAM;
      mock.config["jam.urls"] = [B];
      const ctx = fakeContext();
      ctx.secretValues.set(`jam.session:${B}`, storedAt(B, "t2"));
      activate(ctx);
      mock.uriHandler!.handleUri({ path: `/session/${SES}`, query: `jam=${encodeURIComponent(B + "/")}` });
      await vi.waitFor(() => expect(openFolderCalls()).toHaveLength(1));
      expect(ctx.state.get(`jam.studioJam.${SES}`)).toBe(B);
      expect(hosts(fetchSpy)).toEqual(expect.arrayContaining(["b.example"]));
      expect(hosts(fetchSpy)).not.toContain("jam.example.com");
    });
    fetchSpy.mockRestore();
  });

  it("a link for an unlisted Jam opens nothing and says to add it to jam.urls", async () => {
    mock.reset();
    const fetchSpy = jamFetch();
    try {
      mock.config["jam.url"] = JAM;
      activate(fakeContext());
      mock.answers = ["Open Settings"];
      for (const jam of ["https://c.example", "nope"]) mock.uriHandler!.handleUri({ path: `/session/${SES}`, query: `jam=${encodeURIComponent(jam)}` });
      await vi.waitFor(() => expect(vscode.commands.executeCommand).toHaveBeenCalledWith("workbench.action.openSettings", "jam.urls"));
      expect(vscode.window.showWarningMessage).toHaveBeenCalledWith(
        "Jam: that link is for https://c.example, which isn't in jam.url or jam.urls. Add it to jam.urls to open its sessions.",
        "Open Settings",
      );
      expect(vscode.window.showWarningMessage).toHaveBeenCalledTimes(2);
      expect(fetchSpy).not.toHaveBeenCalled();
      expect(openFolderCalls()).toHaveLength(0);
    } finally {
      fetchSpy.mockRestore();
    }
  });

  it("a link without jam= needs jam.url", async () => {
    mock.reset();
    const fetchSpy = jamFetch();
    try {
      mock.config["jam.urls"] = [B];
      activate(fakeContext());
      mock.uriHandler!.handleUri({ path: `/session/${SES}`, query: "" });
      await vi.waitFor(() => expect(vscode.window.showErrorMessage).toHaveBeenCalledWith("Set jam.url to your Jam's address"));
      expect(fetchSpy).not.toHaveBeenCalled();
    } finally {
      fetchSpy.mockRestore();
    }
  });

  it("a 401 while opening signs out of that Jam, removes its token file, and offers Sign In to it", async () => {
    mock.reset();
    const home = await mkdtemp(path.join(tmpdir(), "jamext-"));
    vi.stubEnv("XDG_CONFIG_HOME", home);
    const calls: Call[] = [];
    const fetchSpy = jamFetch(calls);
    try {
      const file = path.join(home, "jam", "default-app-token.json");
      const ctx = fakeContext();
      mock.config["jam.url"] = JAM;
      ctx.secretValues.set("jam.session", stored("t"));
      activate(ctx);
      mock.answers = ["Sign In"];
      mock.uriHandler!.handleUri({ path: `/session/${SES}`, query: "" });
      await vi.waitFor(() => expect(vscode.env.openExternal).toHaveBeenCalled());
      expect(vscode.window.showWarningMessage).toHaveBeenCalledWith("Your Jam sign-in expired or was revoked.", "Sign In");
      expect(String(vi.mocked(vscode.env.openExternal).mock.calls[0]![0]).startsWith(`${JAM}/app/auth/app-token?`)).toBe(true);
      expect(ctx.secretValues.has("jam.session")).toBe(false);
      await expect(stat(file)).rejects.toThrow();
      expect(calls.filter((c) => c.path === `/app/user/api/sessions/${SES}`)).toHaveLength(1);
    } finally {
      fetchSpy.mockRestore();
      vi.unstubAllEnvs();
    }
  });

  it("a failing sign-out after a 401 is shown, not lost", async () => {
    mock.reset();
    const home = await mkdtemp(path.join(tmpdir(), "jamext-"));
    vi.stubEnv("XDG_CONFIG_HOME", home);
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("", { status: 401 }));
    try {
      const ctx = fakeContext();
      mock.config["jam.url"] = JAM;
      ctx.secretValues.set("jam.session", stored("t"));
      ctx.secrets.delete = async () => {
        throw new Error("keyring locked");
      };
      activate(ctx);
      mock.uriHandler!.handleUri({ path: `/session/${SES}`, query: "" });
      await vi.waitFor(() => expect(vscode.window.showErrorMessage).toHaveBeenCalledWith("keyring locked"));
    } finally {
      fetchSpy.mockRestore();
      vi.unstubAllEnvs();
    }
  });

  it("opening a session re-syncs a missing token file from the stored session", async () => {
    mock.reset();
    const home = await mkdtemp(path.join(tmpdir(), "jamext-"));
    vi.stubEnv("XDG_CONFIG_HOME", home);
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockRejectedValue(new Error("offline"));
    try {
      const file = path.join(home, "jam", "default-app-token.json");
      const ctx = fakeContext();
      mock.config["jam.url"] = JAM;
      ctx.secretValues.set("jam.session", stored("t"));
      activate(ctx);
      mock.uriHandler!.handleUri({ path: `/session/${SES}`, query: "" });
      await vi.waitFor(() => expect(vscode.window.showErrorMessage).toHaveBeenCalledWith("offline"));
      expect(JSON.parse(await readFile(file, "utf8"))).toEqual({ token: "t", jam_url: JAM });
      expect((await stat(file)).mode & 0o777).toBe(0o600);
    } finally {
      fetchSpy.mockRestore();
      vi.unstubAllEnvs();
    }
  });

  it("Open Session lists the sessions you may SSH into and opens the one picked", async () => {
    mock.reset();
    await sshHome();
    const fetchSpy = jamFetch();
    await withRemoteSsh(async () => {
      mock.config["jam.url"] = JAM;
      const ctx = fakeContext();
      ctx.secretValues.set("jam.session", stored("t2"));
      activate(ctx);
      vi.mocked(vscode.window.showQuickPick).mockImplementationOnce((async (items: unknown) => (items as unknown[])[0]) as never);
      await mock.commands.get("jam.openSession")!();
      const items = vi.mocked(vscode.window.showQuickPick).mock.calls[0]![0] as { label: string; session: string }[];
      expect(items.map((i) => i.session)).toEqual([SES]);
      await vi.waitFor(() => expect(openFolderCalls()).toHaveLength(1));
    });
    fetchSpy.mockRestore();
  });

  it("Open Session with two Jams asks which Jam first", async () => {
    mock.reset();
    const fetchSpy = jamFetch();
    try {
      mock.config["jam.url"] = JAM;
      mock.config["jam.urls"] = [B];
      const ctx = fakeContext();
      ctx.secretValues.set(`jam.session:${B}`, storedAt(B, "t2"));
      activate(ctx);
      vi.mocked(vscode.window.showQuickPick).mockImplementationOnce(async () => B as never);
      await mock.commands.get("jam.openSession")!();
      expect(vi.mocked(vscode.window.showQuickPick).mock.calls[0]).toEqual([[JAM, B], { placeHolder: "Open a session of which Jam?" }]);
      expect(hosts(fetchSpy)).toEqual(["b.example"]);
    } finally {
      fetchSpy.mockRestore();
    }
  });
});

describe("studio windows", () => {
  const remoteFolder = () => {
    (vscode.workspace as { workspaceFolders: unknown }).workspaceFolders = [{ uri: { scheme: "vscode-remote", authority: `ssh-remote+jam-${SES}` } }];
  };

  it("Forget Host Key in a studio window uses the workspace folder's authority", async () => {
    mock.reset();
    const home = await mkdtemp(path.join(tmpdir(), "jamext-"));
    const bin = path.join(home, "bin");
    const out = path.join(home, "args");
    await mkdir(bin);
    await mkdir(path.join(home, ".ssh"));
    await writeFile(path.join(home, ".ssh", "known_hosts"), "x\n");
    await writeFile(path.join(bin, "ssh-keygen"), `#!/bin/sh\necho "$@" > ${out}\n`, { mode: 0o755 });
    vi.stubEnv("HOME", home);
    vi.stubEnv("PATH", bin);
    try {
      remoteFolder();
      activate(fakeContext());
      mock.answers = ["Forget"];
      await mock.commands.get("jam.forgetHostKey")!();
      expect(vscode.window.showErrorMessage).not.toHaveBeenCalled();
      expect(vscode.window.showInformationMessage).toHaveBeenCalledWith(expect.stringContaining(`jam-${SES}?`), "Forget");
      expect((await readFile(out, "utf8")).trim()).toBe(`-R jam-${SES} -f ${path.join(home, ".ssh", "known_hosts")}`);
    } finally {
      vi.unstubAllEnvs();
    }
  });

  it("a studio window recorded for Jam B checks for updates with B", async () => {
    mock.reset();
    const fetchSpy = jamFetch();
    try {
      mock.config["jam.url"] = JAM;
      mock.config["jam.urls"] = [B];
      const ctx = fakeContext();
      ctx.secretValues.set("jam.session", stored("t2"));
      ctx.secretValues.set(`jam.session:${B}`, storedAt(B, "t2"));
      ctx.state.set(`jam.studioJam.${SES}`, B);
      (ctx as { extension?: unknown }).extension = { packageJSON: { version: "0.4.0" } };
      remoteFolder();
      activate(ctx);
      await vi.waitFor(() => expect(hosts(fetchSpy)).toContain("b.example"));
      expect(hosts(fetchSpy)).not.toContain("jam.example.com");
      expect(mock.output.join("\n")).toContain(`window: studio session ${SES} on ${B}`);
    } finally {
      fetchSpy.mockRestore();
    }
  });
});

describe("updates", () => {
  it("a signed-in window offers Jam's newer extension, installs the downloaded .vsix and reloads", async () => {
    mock.reset();
    mock.config["jam.url"] = JAM;
    mock.answers.push("Update", "Reload Window");
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const u = new URL(String(input));
      if (u.pathname === "/me/vscode") return Response.json({ available: true, version: "0.5.0" });
      if (u.pathname === "/me/vscode/jam.vsix") return new Response(new Uint8Array([7, 7]));
      return Response.json({});
    });
    try {
      const ctx = fakeContext();
      ctx.secretValues.set("jam.session", stored("t2"));
      (ctx as { extension?: unknown }).extension = { packageJSON: { version: "0.4.0" } };
      activate(ctx);
      await vi.waitFor(() => expect(vscode.commands.executeCommand).toHaveBeenCalledWith("workbench.action.reloadWindow"));
      expect(vscode.window.showInformationMessage).toHaveBeenCalledWith("A Jam extension update is available: 0.5.0 (you have 0.4.0).", "Update", "Later");
      const install = vi.mocked(vscode.commands.executeCommand).mock.calls.find((c) => c[0] === "workbench.extensions.installExtension")!;
      const file = (install[1] as { fsPath: string }).fsPath;
      expect(file.endsWith("/updates/jam-vscode_0.5.0.vsix")).toBe(true);
      expect([...(await readFile(file))]).toEqual([7, 7]);
    } finally {
      fetchSpy.mockRestore();
    }
  });

  it("two windows on one global storage make one offer, through a lock file there", async () => {
    mock.reset();
    mock.config["jam.url"] = JAM;
    const fetchSpy = vi.spyOn(globalThis, "fetch").mockImplementation(async () => Response.json({ available: true, version: "0.5.0" }));
    try {
      const a = fakeContext();
      const b = fakeContext(a.globalStorageUri.fsPath);
      for (const ctx of [a, b]) {
        ctx.secretValues.set("jam.session", stored("t2"));
        (ctx as { extension?: unknown }).extension = { packageJSON: { version: "0.4.0" } };
        activate(ctx);
      }
      await vi.waitFor(() => expect(vscode.window.showInformationMessage).toHaveBeenCalled());
      await new Promise((r) => setTimeout(r, 400));
      expect(vscode.window.showInformationMessage).toHaveBeenCalledTimes(1);
      expect((await stat(path.join(a.globalStorageUri.fsPath, "locks"))).isDirectory()).toBe(true);
    } finally {
      fetchSpy.mockRestore();
    }
  });

  it("a dev build never checks", async () => {
    mock.reset();
    mock.config["jam.url"] = JAM;
    const calls: Call[] = [];
    const fetchSpy = jamFetch(calls);
    try {
      const ctx = fakeContext();
      ctx.secretValues.set("jam.session", stored("t2"));
      activate(ctx);
      await new Promise((r) => setTimeout(r, 50));
      expect(calls.some((c) => c.path.startsWith("/me/vscode"))).toBe(false);
    } finally {
      fetchSpy.mockRestore();
    }
  });
});
