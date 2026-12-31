// Opening a session's studio window over Remote-SSH. Pure: the VS Code
// surface is the Ui interface, built in extension.ts.
import type { JamApi } from "./api";
import type { RailResponse } from "../../app/src/api/types.js" with { "resolution-mode": "import" };
import { ApiError, SignedOutError } from "./api";
import type { Editor } from "./editor";
import { certErrorMessage } from "./ssh/cert";
import type { SshResult } from "./ssh/setup";
import { SESSION_ID_RE } from "./uri";

export interface Ui {
  error(msg: string, ...actions: string[]): Promise<string | undefined>;
  info(msg: string, ...actions: string[]): Promise<string | undefined>;
  pick<T extends { label: string }>(items: T[], placeholder: string): Promise<T | undefined>;
  openExternal(url: string): Promise<void>;
  // Opens uri in a new window, focusing one already on it.
  openFolder(uri: string): Promise<void>;
  // writeStudioFile writes a studio workspace file (studioWorkspace) into the
  // extension's studios directory and returns its URI.
  writeStudioFile(name: string, text: string): Promise<string>;
  hasRemoteSsh(): boolean;
  installRemoteSsh(): Promise<void>;
  getGlobal(section: string, key: string): unknown;
  setGlobal(section: string, key: string, v: unknown): Promise<void>;
  remembered(key: string): boolean;
  remember(key: string): Promise<void>;
  windowAuthority(): string | undefined;
  // Runs work under a non-cancellable progress notification; step(msg) updates it.
  progress<T>(title: string, work: (step: (msg: string) => void) => Promise<T>): Promise<T>;
}

export const remoteUri = (studio: string): string => `vscode-remote://ssh-remote+jam-${studio}/home/agent/workspace`;

// A studio window opens from a local workspace file on its remote folder, so
// its title bar can take the session's color (the architecture book's session-colors.md)
// without writing settings into the studio's own workspace.
export const studioFileName = (studio: string): string => `jam-${studio}.code-workspace`;

const COLOR_RE = /^#[0-9a-f]{6}$/;

// studioWorkspace is the studio's workspace file: its remote folder, named
// for the session (label: its name, else its id), the window title naming it
// in place of the file's "jam-<studio> (Workspace)", and with a color, the
// title bar in it (dimmed when the window is inactive).
export function studioWorkspace(studio: string, color: string, label = ""): string {
  // "$" would start a window.title variable.
  const name = label.replace(/[$\s]+/g, " ").trim() || studio;
  const settings: Record<string, unknown> = {
    "window.title": `\${dirty}\${activeEditorShort}\${separator}${name}\${separator}\${appName}`,
  };
  if (COLOR_RE.test(color)) {
    settings["workbench.colorCustomizations"] = {
      "titleBar.activeBackground": color,
      "titleBar.activeForeground": "#ffffff",
      "titleBar.inactiveBackground": `${color}99`,
      "titleBar.inactiveForeground": "#ffffffaa",
    };
  }
  const w = { folders: [{ uri: remoteUri(studio), name }], remoteAuthority: `ssh-remote+jam-${studio}`, settings };
  return JSON.stringify(w, null, 2) + "\n";
}

export function webUrl(base: string, channel: string): string {
  return channel ? `${base}/app/user/c/${encodeURIComponent(channel)}` : `${base}/app/user/`;
}

export type OpenDeps = {
  ui: Ui;
  editor: Editor;
  // remember records which Jam a session's studio window belongs to.
  remember?: (id: string, jam: string) => Promise<void>;
  // signedIn is jam's API, from its stored sign-in or a fresh one.
  signedIn: (jam: string) => Promise<{ api: JamApi; url: string }>;
  ssh: (api: JamApi, jam: string, studio: string) => Promise<SshResult>;
  // The "Jam" output channel. Never pass it a token.
  log: (m: string) => void;
};

const WEB = "Open in the web app";
const ASKED = "jam.askedLocalServerDownload";
const ASKED_BACKEND = "jam.askedConnectionBackend";

// "ssh-remote+jam-<id>", or Remote-SSH's hex-encoded JSON form of the same host
// ("ssh-remote+<hex of {"hostName":"jam-<id>",…}>"). Anything else has no studio.
export function studioFromAuthority(a: string | undefined): string | undefined {
  const p = "ssh-remote+";
  if (!a?.startsWith(p)) return undefined;
  let host = a.slice(p.length);
  if (/^(?:[0-9a-f]{2})+$/i.test(host) && !host.startsWith("jam-")) {
    try {
      const o: unknown = JSON.parse(Buffer.from(host, "hex").toString("utf8"));
      const h = o && typeof o === "object" ? (o as { hostName?: unknown }).hostName : undefined;
      if (typeof h !== "string") return undefined;
      host = h;
    } catch {
      return undefined;
    }
  }
  if (!host.startsWith("jam-")) return undefined;
  const id = host.slice(4);
  return SESSION_ID_RE.test(id) ? id : undefined;
}

type UriLike = { scheme: string; authority: string };
// The window's remote authority. env.remoteAuthority is proposed API, so read
// it off the first vscode-remote folder (or the workspace file).
export function windowAuthority(w: { workspaceFolders?: readonly { uri: UriLike }[]; workspaceFile?: UriLike }): string | undefined {
  for (const u of [...(w.workspaceFolders ?? []).map((f) => f.uri), ...(w.workspaceFile ? [w.workspaceFile] : [])]) {
    if (u.scheme === "vscode-remote") return u.authority;
  }
  return undefined;
}

type Step = (m: string) => void;
type Fail = (msg: string, ...actions: string[]) => Promise<string | undefined>;

// withSession validates the id (so a crafted link reaches no API call and no
// file), then runs work under progress, logging every step and outcome
// prefixed with the session id. A SignedOutError (401) propagates to the
// caller's sign-out.
async function withSession(
  d: OpenDeps,
  id: string,
  title: string,
  work: (c: { step: Step; log: (m: string) => void; fail: Fail }) => Promise<void>,
): Promise<void> {
  const log = (m: string) => d.log(`[${id}] ${m}`);
  if (!SESSION_ID_RE.test(id)) {
    d.log(`open: refused a bad session id (${JSON.stringify(id.slice(0, 80))})`);
    await d.ui.error("That isn't a Jam session link.");
    return;
  }
  const fail: Fail = async (msg, ...actions) => {
    log(`stopped: ${msg}`);
    return d.ui.error(msg, ...actions);
  };
  try {
    await d.ui.progress(title, (report) =>
      work({
        log,
        fail,
        step: (m) => {
          log(m);
          report(m);
        },
      }),
    );
  } catch (e) {
    log(`error: ${e instanceof Error ? e.message : String(e)}`);
    throw e;
  }
}

// checkSession signs in to jam and reads the session's head; a 404 is shown
// (with the web app) and gives undefined.
async function checkSession(d: OpenDeps, jam: string, id: string, step: Step, log: (m: string) => void, fail: Fail) {
  step("checking the session");
  const { api, url } = await d.signedIn(jam);
  try {
    const head = await api.sessionHead(id);
    log(`session found: ${head.label}`);
    return { api, url, head };
  } catch (e) {
    if (e instanceof ApiError && e.status === 404) {
      if ((await fail("No such session, or you can't see it.", WEB)) === WEB) await d.ui.openExternal(`${url}/app/user/`);
      return undefined;
    }
    throw e;
  }
}

type Head = Awaited<ReturnType<JamApi["sessionHead"]>>;

// prepareSsh is what a studio window needs first: SSH access to the session,
// Remote-SSH, and the SSH setup (key, cert, ssh_config block) via d.ssh. It
// reports a failure through fail and gives false; a SignedOutError propagates.
// The setup runs before every remote open: OpenSSH loads the cert before the
// ProxyCommand runs, so ssh-proxy's renewal only helps the next connection.
async function prepareSsh(
  d: OpenDeps,
  s: { api: JamApi; url: string; head: Head },
  id: string,
  step: Step,
  log: (m: string) => void,
  fail: Fail,
): Promise<boolean> {
  const { ui } = d;
  const { api, url, head } = s;
  if (head.ssh === "") {
    const msg = `You can't SSH into ${head.label}'s studio (ask an operator to share it).`;
    if ((await fail(msg, WEB)) === WEB) await ui.openExternal(webUrl(url, head.channel));
    return false;
  }
  if (!ui.hasRemoteSsh()) {
    if ((await fail(`Connecting to a studio needs ${d.editor.remoteSsh.name} extension.`, "Install")) === "Install") await ui.installRemoteSsh();
    return false;
  }
  step(`setting up SSH for ${head.label}`);
  try {
    const r = await d.ssh(api, url, id);
    log(`ssh ready: alias ${r.alias}`);
    return true;
  } catch (e) {
    if (e instanceof SignedOutError) throw e;
    await fail(e instanceof ApiError ? certErrorMessage(e, id) : e instanceof Error ? e.message : String(e));
    return false;
  }
}

// openSession sets up SSH for jam's session's studio and opens its studio
// window over Remote-SSH, from its workspace file (written fresh, so its color
// is current): a new window, or the one already on it.
export async function openSession(d: OpenDeps, jam: string, id: string): Promise<void> {
  const { ui } = d;
  await withSession(d, id, `Jam: opening ${id}…`, async ({ step, log, fail }) => {
    const s = await checkSession(d, jam, id, step, log, fail);
    if (!s || !(await prepareSsh(d, s, id, step, log, fail))) return;
    // The setting is global (every host), so it's never set without asking.
    if (d.editor.nativeBackend && !ui.remembered(ASKED_BACKEND) && ui.getGlobal("remote.SSH", "connectionBackend") !== "native") {
      log("asking about Remote-SSH connectionBackend");
      const a = await ui.info(
        "Jam studios accept only Jam-signed certificates, which need the local ssh client. Set Remote-SSH's connectionBackend to 'native'?",
        "Set it",
        "Not now",
      );
      if (a === "Set it") await ui.setGlobal("remote.SSH", "connectionBackend", "native");
      await ui.remember(ASKED_BACKEND);
      log(`connectionBackend answer: ${a ?? "dismissed"}`);
    }
    if (d.editor.localServerDownload && !ui.remembered(ASKED) && ui.getGlobal("remote.SSH", "localServerDownload") !== "always") {
      log("asking about Remote-SSH localServerDownload");
      const a = await ui.info(
        "Jam studios can't download VS Code Server themselves. Set Remote-SSH's localServerDownload to 'always'?",
        "Set it",
        "Not now",
      );
      if (a === "Set it") await ui.setGlobal("remote.SSH", "localServerDownload", "always");
      await ui.remember(ASKED);
      log(`localServerDownload answer: ${a ?? "dismissed"}`);
    }
    await d.remember?.(id, s.url);
    step("opening the window");
    const uri = await ui.writeStudioFile(studioFileName(id), studioWorkspace(id, s.head.color ?? "", s.head.label));
    log(`openFolder ${uri}`);
    await ui.openFolder(uri);
    log("openFolder returned");
  });
}

// studioWindowJam is the Jam a studio window belongs to: the one it was
// opened from (recorded), while it is still listed; else the default, list[0].
export function studioWindowJam(list: string[], recorded: string | undefined): string | undefined {
  return recorded !== undefined && list.includes(recorded) ? recorded : list[0];
}

type AgentItem = RailResponse["agents"][number];
export type SessionPick = { label: string; description?: string; detail?: string; session: string };

// sessionPicks is the rail's live sessions (its Agents section) the viewer
// may SSH into, in the rail's order.
export async function sessionPicks(api: JamApi): Promise<SessionPick[]> {
  const rail = await api.rail();
  return (rail.agents ?? [])
    .filter((a: AgentItem) => a.ssh)
    .map((a: AgentItem) => ({
      label: a.card.name || a.session,
      ...(a.project ? { description: a.project } : {}),
      ...(a.card.mission ? { detail: a.card.mission } : {}),
      session: a.session,
    }));
}

// pickSession lists jam's sessions you may SSH into and opens the one picked.
export async function pickSession(d: OpenDeps, jam: string): Promise<void> {
  const { api } = await d.signedIn(jam);
  const picks = await sessionPicks(api);
  if (picks.length === 0) {
    await d.ui.info("No live session you can SSH into.");
    return;
  }
  const p = await d.ui.pick(picks, "Open which session's studio?");
  if (p) await openSession(d, jam, p.session);
}
