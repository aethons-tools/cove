// Opening a session's studio window over Remote-SSH. Pure: the VS Code
// surface is the Ui interface, built in extension.ts.
import type { JamApi } from "./api";
import type { RailResponse } from "../../app/src/api/types.js" with { "resolution-mode": "import" };
import { ApiError, SignedOutError } from "./api";
import type { Editor } from "./editor";
import { certErrorMessage } from "./ssh/cert";
import type { SshResult } from "./ssh/setup";
import { LEGACY_RE } from "./bridge/intents";
import { hubJamOf } from "./jams";
import { CHANNEL_RE, SESSION_ID_RE } from "./uri";

export interface Ui {
  error(msg: string, ...actions: string[]): Promise<string | undefined>;
  info(msg: string, ...actions: string[]): Promise<string | undefined>;
  pick<T extends { label: string }>(items: T[], placeholder: string): Promise<T | undefined>;
  openExternal(url: string): Promise<void>;
  // Opens uri in a new window, focusing one already on it.
  openFolder(uri: string): Promise<void>;
  // writeStudioFile writes a studio workspace file (studioWorkspace) into the
  // extension's studios directory and returns its URI; studioFile is that URI
  // when the file exists.
  writeStudioFile(name: string, text: string): Promise<string>;
  studioFile(name: string): Promise<string | undefined>;
  // Opens a Jam's hub window (default: this window's Jam), writing its
  // workspace file if missing, or focuses it.
  openHub(jam?: string): Promise<void>;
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

// focusStudioUri is what brings a studio's window to the front: its
// workspace file, or for a window opened before those, its remote folder.
export async function focusStudioUri(ui: Pick<Ui, "studioFile">, studio: string): Promise<string> {
  return (await ui.studioFile(studioFileName(studio))) ?? remoteUri(studio);
}

export function webUrl(base: string, channel: string): string {
  return channel ? `${base}/app/user/c/${encodeURIComponent(channel)}` : `${base}/app/user/`;
}

export type OpenDeps = {
  ui: Ui;
  editor: Editor;
  // remember records which Jam a session's studio window belongs to.
  remember?: (id: string) => Promise<void>;
  signedIn: () => Promise<{ api: JamApi; url: string }>;
  ssh: (api: JamApi, studio: string) => Promise<SshResult>;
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

// checkSession signs in and reads the session's head; a 404 is shown (with
// the web app) and gives undefined.
async function checkSession(d: OpenDeps, id: string, step: Step, log: (m: string) => void, fail: Fail) {
  step("checking the session");
  const { api, url } = await d.signedIn();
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
    const r = await d.ssh(api, id);
    log(`ssh ready: alias ${r.alias}`);
    return true;
  } catch (e) {
    if (e instanceof SignedOutError) throw e;
    await fail(e instanceof ApiError ? certErrorMessage(e, id) : e instanceof Error ? e.message : String(e));
    return false;
  }
}

// openSession sets up SSH for the session's studio and opens its studio
// window over Remote-SSH, from its workspace file (written fresh, so its color
// is current): a new window, or the one already on it. The studio
// window marks itself connected when it starts.
export async function openSession(d: OpenDeps, id: string): Promise<void> {
  const { ui } = d;
  await withSession(d, id, `Jam: opening ${id}…`, async ({ step, log, fail }) => {
    const s = await checkSession(d, id, step, log, fail);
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
    await d.remember?.(id);
    step("opening the window");
    const uri = await ui.writeStudioFile(studioFileName(id), studioWorkspace(id, s.head.color ?? "", s.head.label));
    log(`openFolder ${uri}`);
    await ui.openFolder(uri);
    log("openFolder returned");
  });
}

// A studio window refreshes its session's connected mark every
// CONNECTED_BEAT_MS; a mark older than CONNECTED_STALE_MS is a window that
// went away without clearing it (closed, crashed, VS Code quit).
export const CONNECTED_BEAT_MS = 30_000;
export const CONNECTED_STALE_MS = 90_000;

// connectedSet keeps, per session, the mark "a studio (remote) window for this
// session is open": the time a studio window last refreshed it (ms since the
// epoch). A studio window sets it on activation, refreshes it every
// CONNECTED_BEAT_MS and clears it on deactivate; a stale mark, or anything
// not a time, is not connected. One key per session (jam.connected.<id>, in
// a Memento such as globalState), so windows never overwrite each other's.
export function connectedSet(
  st: { get<T>(k: string): T | undefined; update(k: string, v: unknown): Thenable<void>; keys(): readonly string[] },
  now: () => number = Date.now,
) {
  const PREFIX = "jam.connected.";
  const key = (id: string) => `${PREFIX}${id}`;
  const isConnected = (id: string) => {
    if (!SESSION_ID_RE.test(id)) return false;
    const at = st.get<unknown>(key(id));
    return typeof at === "number" && Math.abs(now() - at) < CONNECTED_STALE_MS;
  };
  return {
    isConnected,
    // list is the sessions with a fresh mark (the rail's ▣).
    list: () => st.keys().filter((k) => k.startsWith(PREFIX)).map((k) => k.slice(PREFIX.length)).filter(isConnected),
    setConnected: async (id: string, on: boolean) => {
      if (SESSION_ID_RE.test(id)) await st.update(key(id), on ? now() : undefined);
    },
  };
}

// A hub is a window on a Jam's hub file (jams.ts hubFileFor: a workspace with
// no folders) in the extension's global storage hub directory.
export const HUB_WORKSPACE = JSON.stringify({ folders: [] }, null, 2) + "\n";

export type WindowKind = { kind: "session"; id: string } | { kind: "hub"; file: string };

// windowKind is what a window is to Jam: a session's studio window (a jam-<id>
// remote), a hub (workspace file <hubDir>/Jam Hub (….code-workspace; hubDir as a URI, whose
// scheme is globalStorageUri's), or nothing. The directory compares
// case-insensitively on darwin and win32 (case-insensitive file systems, drive letters).
export function windowKind(
  w: { workspaceFolders?: readonly { uri: UriLike }[]; workspaceFile?: UriLike & { path: string } },
  hubDir: { scheme: string; path: string },
  platform: string,
): WindowKind | undefined {
  const remote = studioFromAuthority(windowAuthority(w));
  if (remote) return { kind: "session", id: remote };
  const f = w.workspaceFile;
  if (!f || f.scheme !== hubDir.scheme) return undefined;
  const fold = platform === "darwin" || platform === "win32";
  const norm = (p: string) => {
    const q = p.replace(/\\/g, "/").replace(/\/+$/, "");
    return fold ? q.toLowerCase() : q;
  };
  const slash = f.path.lastIndexOf("/");
  if (slash < 0 || norm(f.path.slice(0, slash)) !== norm(hubDir.path)) return undefined;
  const name = f.path.slice(slash + 1);
  return /^Jam Hub \(.+\)\.code-workspace$/.test(name) ? { kind: "hub", file: name } : undefined;
}

// windowJam is the Jam a window shows: a hub's own (none when that Jam is no
// longer listed), a studio window's recorded one, an ordinary window's chosen
// one; else (or when that isn't listed) the default, list[0].
export function windowJam(
  k: WindowKind | undefined,
  list: string[],
  o: { studioJam(id: string): string | undefined; chosen: string | undefined },
): string | undefined {
  if (k?.kind === "hub") return hubJamOf(k.file, list);
  const want = k?.kind === "session" ? o.studioJam(k.id) : o.chosen;
  return want !== undefined && list.includes(want) ? want : list[0];
}

// A pending hub request older than PENDING_MAX_MS is stale (its window gave up).
export const PENDING_MAX_MS = 60_000;

// Pending is what a pending hub request opens: a conversation's tab, or a
// session's (vscode-hub.md#session-tabs).
export type Pending = { channel: string } | { session: string };
// PendingRequest is hub/pending-<host>.json: what to open, and when it was asked.
export type PendingRequest = Pending & { at: number };

export type GoDeps = {
  // windowJam is this window's Jam; isHub says this window is its hub.
  windowJam: string | undefined;
  isConnected(id: string): boolean;
  openSession(id: string): Promise<void>;
  // focusStudio brings a studio window to the front with no sign-in (another Jam's).
  focusStudio(id: string): Promise<void>;
  isHub: boolean;
  // ownSession is a studio window's own session: going there reopens its tab.
  ownSession?: string;
  openTab(channel: string): void;
  // openSessionTab opens a session's tab in this window, the hub.
  openSessionTab(session: string): void;
  writePending(jam: string, p: PendingRequest): Promise<void>;
  openHub(jam: string): Promise<void>;
  now(): number;
};

// goTo goes to jam's conversation: with viaWindow, its session's studio window
// when one is open (this window's own: its conversation tab), else its tab in
// jam's hub. Outside that hub it leaves a pending request (the hub reads it on
// activation and focus) and opens or focuses the hub. A rail click passes
// viaWindow false: the tab even when a window is open (a double-click opens the window).
export async function goTo(d: GoDeps, jam: string, channel: string, session: string, viaWindow = true): Promise<void> {
  const here = jam === d.windowJam;
  if (here && session && session === d.ownSession) return d.openTab(channel);
  if (viaWindow && session && d.isConnected(session)) return here ? d.openSession(session) : d.focusStudio(session);
  if (here && d.isHub) return d.openTab(channel);
  await d.writePending(jam, { channel, at: d.now() });
  await d.openHub(jam);
}

// goToSession goes to a session's tab in jam's hub: from any other window, by
// a pending request (as goTo's) and opening or focusing that hub. A
// double-click, not this, opens the session's studio window.
export async function goToSession(d: GoDeps, jam: string, session: string): Promise<void> {
  if (jam === d.windowJam && d.isHub) return d.openSessionTab(session);
  await d.writePending(jam, { session, at: d.now() });
  await d.openHub(jam);
}

// readPending is what a pending request opens, if raw is a fresh, valid one.
export function readPending(raw: string | undefined, now: number): Pending | undefined {
  if (!raw) return undefined;
  let o: unknown;
  try {
    o = JSON.parse(raw);
  } catch {
    return undefined;
  }
  if (!o || typeof o !== "object" || Array.isArray(o)) return undefined;
  const { channel, session, at } = o as { channel?: unknown; session?: unknown; at?: unknown };
  if (typeof at !== "number" || now - at > PENDING_MAX_MS || at - now > PENDING_MAX_MS) return undefined;
  if (typeof session === "string") return SESSION_ID_RE.test(session) ? { session } : undefined;
  if (typeof channel !== "string" || !(CHANNEL_RE.test(channel) || LEGACY_RE.test(channel))) return undefined;
  return { channel };
}

export type RailRow = RailResponse["me"][number];
export type SessionPick = { label: string; description?: string; detail?: string; row: RailRow };

// Me's rows of a dm with a live agent (its status card) or a work log with a
// live session, needs-you first, one per channel. A dm belongs to no project,
// so its pick shows its agent's (from its card: Agents lists only a non-admin's
// own sessions).
export async function sessionPicks(api: JamApi): Promise<SessionPick[]> {
  const rail = await api.rail();
  const seen = new Set<string>();
  const rows: RailRow[] = [];
  for (const r of rail.me ?? []) {
    if ((!r.card && r.kind !== "work") || !(r.phase || r.needsYou) || seen.has(r.id)) continue;
    seen.add(r.id);
    rows.push(r);
  }
  return [...rows.filter((r) => r.needsYou), ...rows.filter((r) => !r.needsYou)].map((r) => ({
    label: (r.needsYou ? "$(bell) " : "") + r.label,
    description: r.card?.project || r.project,
    detail: r.mission,
    row: r,
  }));
}

export async function sessionOfPick(api: JamApi, p: SessionPick): Promise<string | undefined> {
  return (await api.conversation(p.row.id)).session || undefined;
}

export async function pickSession(d: OpenDeps): Promise<void> {
  const { api } = await d.signedIn();
  const p = await d.ui.pick(await sessionPicks(api), "Open which session's studio?");
  if (!p) return;
  const session = await sessionOfPick(api, p);
  if (!session) {
    await d.ui.error("That conversation has no session you can open");
    return;
  }
  await openSession(d, session);
}
