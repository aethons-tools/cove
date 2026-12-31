// The VS Code layer: the only module that imports vscode. It builds the real
// dependencies and wires the commands and the URI handler to the pure
// modules beside it.
import { execFile } from "node:child_process";
import * as fsp from "node:fs/promises";
import * as os from "node:os";
import { promisify } from "node:util";
import * as vscode from "vscode";
import { JamApi, SignedOutError } from "./api";
import { Auth } from "./auth";
import { appFor, jamList } from "./jams";
import { Auths } from "./auths";
import { normalizeJamUrl, settings } from "./config";
import { editorFor } from "./editor";
import { forgetHostKey } from "./hostkey";
import { Lock } from "./lock";
import { openSession, pickSession, studioFromAuthority, studioWindowJam, windowAuthority } from "./open";
import type { OpenDeps, Ui } from "./open";
import { appTokenPath, configDir, knownHostsFile, sshConfigFile } from "./paths";
import { findSshKeygen } from "./ssh/cli";
import { listJamStudios } from "./ssh/config";
import type { ExecFile } from "./ssh/keys";
import { ensureSsh } from "./ssh/setup";
import { SESSION_ID_RE, route } from "./uri";
import { Updater } from "./update";

const run: ExecFile = (file, args) => promisify(execFile)(file, args).then((r) => ({ stdout: String(r.stdout), stderr: String(r.stderr) }));

const jamSettings = () => {
  const c = vscode.workspace.getConfiguration("jam");
  return settings((k) => c.get(k));
};

export function activate(ctx: vscode.ExtensionContext): void {
  // studioDir holds the studio windows' workspace files (open.ts studioWorkspace).
  const studioDir = vscode.Uri.joinPath(ctx.globalStorageUri, "studios");
  // A studio workspace file is opened by its file: URI: global storage can be
  // vscode-userdata: (VSCodium), which the window opener can't read, so it
  // misses the file's remoteAuthority and opens a local window (ENOPRO).
  const studioFileUri = (name: string) => vscode.Uri.file(vscode.Uri.joinPath(studioDir, name).fsPath);
  const jams = () => {
    const c = vscode.workspace.getConfiguration("jam");
    return jamList(String(c.get("url") ?? ""), c.get("urls"));
  };
  // defaultJam is jam.url, or why it can't be used.
  const defaultJam = (): string | Error => jamSettings().url;
  // A studio window (a jam-<id> remote) keeps the Jam it was opened from.
  const windowStudio = studioFromAuthority(windowAuthority(vscode.workspace));
  const studioJamKey = (id: string) => `jam.studioJam.${id}`;
  const windowJam = (): string | undefined =>
    windowStudio ? studioWindowJam(jams().list, ctx.globalState.get<string>(studioJamKey(windowStudio))) : undefined;

  // One sign-in per Jam (auths.ts).
  const auths = new Auths({
    make: (key, tokenFile) =>
      new Auth({
        secrets: ctx.secrets,
        openExternal: (u) => vscode.env.openExternal(vscode.Uri.parse(u)),
        fetch: (...a) => fetch(...a),
        uriScheme: vscode.env.uriScheme,
        hostname: os.hostname(),
        tokenFile,
        key,
      }),
    defaultUrl: () => {
      const u = defaultJam();
      return u instanceof Error ? undefined : u;
    },
    tokenFile: (app) => appTokenPath(configDir(process.env, os.homedir()), app),
  });

  const show = (x: unknown) => void vscode.window.showErrorMessage(x instanceof Error ? x.message : String(x));

  // pickJam is the Jam a command acts on: the only one listed, else the one
  // picked (undefined: dismissed).
  const pickJam = async (placeholder: string): Promise<string | undefined> => {
    const { list } = jams();
    if (list.length === 0) {
      const u = defaultJam();
      throw u instanceof Error ? u : new Error("Set jam.url to your Jam's address");
    }
    if (list.length === 1) return list[0];
    return vscode.window.showQuickPick(list, { placeHolder: placeholder });
  };

  const signInWithProgress = (url: string) =>
    vscode.window.withProgress(
      {
        location: vscode.ProgressLocation.Notification,
        title: jams().list.length > 1 ? `Signing in to ${url} in your browser…` : "Signing in to Jam in your browser…",
        cancellable: true,
      },
      (_p, token) => {
        const a = auths.authFor(url);
        token.onCancellationRequested(() => a.cancel());
        return a.signIn(url);
      },
    );

  const signInTo = async (url: string): Promise<void> => {
    const s = await signInWithProgress(url);
    void vscode.window.showInformationMessage(jams().list.length > 1 ? `Signed in to ${url} as ${s.user}` : `Signed in to Jam as ${s.user}`);
  };

  // signedOut clears a Jam's sign-in after it refused the token, and offers
  // to sign in again. A failing sign-out (e.g. a locked keyring) is shown.
  const signedOut = async (jam: string): Promise<void> => {
    await auths.authFor(jam).signOut();
    const pick = await vscode.window.showWarningMessage("Your Jam sign-in expired or was revoked.", "Sign In");
    if (pick === "Sign In") await signInTo(jam);
  };

  // guard runs a command body, sending a SignedOutError to signedOut and
  // showing any other error.
  const guard = (fn: () => Promise<void>) => async (): Promise<void> => {
    try {
      await fn();
    } catch (e) {
      if (!(e instanceof SignedOutError) || e.jam === "") return show(e);
      await signedOut(e.jam).catch(show);
    }
  };

  const output = vscode.window.createOutputChannel("Jam");
  ctx.subscriptions.push(output);
  const log = (m: string) => output.appendLine(m);
  log(`window: ${windowStudio ? `studio session ${windowStudio} on ${windowJam() ?? "no Jam"}` : "no session"}`);
  const { bad } = jams();
  if (bad.length > 0) log(`jam.urls: skipped ${bad.length} entr${bad.length === 1 ? "y" : "ies"} that aren't Jam addresses`);

  const editor = editorFor(vscode.env.uriScheme);
  const ui: Ui = {
    error: async (m, ...a) => vscode.window.showErrorMessage(m, ...a),
    info: async (m, ...a) => vscode.window.showInformationMessage(m, ...a),
    pick: async (items, placeholder) => vscode.window.showQuickPick(items, { placeHolder: placeholder }),
    openExternal: async (u) => void (await vscode.env.openExternal(vscode.Uri.parse(u))),
    openFolder: async (u) => void (await vscode.commands.executeCommand("vscode.openFolder", vscode.Uri.parse(u), { forceNewWindow: true })),
    writeStudioFile: async (name, text) => {
      await fsp.mkdir(studioDir.fsPath, { recursive: true });
      const f = studioFileUri(name);
      await fsp.writeFile(f.fsPath, text);
      return f.toString();
    },
    hasRemoteSsh: () => vscode.extensions.getExtension(editor.remoteSsh.id) !== undefined,
    installRemoteSsh: async () => void (await vscode.commands.executeCommand("workbench.extensions.installExtension", editor.remoteSsh.id)),
    getGlobal: (section, key) => vscode.workspace.getConfiguration(section).inspect(key)?.globalValue,
    setGlobal: (section, key, v) => Promise.resolve(vscode.workspace.getConfiguration(section).update(key, v, vscode.ConfigurationTarget.Global)),
    remembered: (k) => ctx.globalState.get<boolean>(k) === true,
    remember: async (k) => ctx.globalState.update(k, true),
    windowAuthority: () => windowAuthority(vscode.workspace),
    progress: (title, work) =>
      Promise.resolve(
        vscode.window.withProgress({ location: vscode.ProgressLocation.Notification, title }, (p) => work((message) => p.report({ message }))),
      ),
  };

  // The API is built only from auths.authFor(jam).session(jam): the stored
  // session, else a fresh sign-in.
  const openDeps: OpenDeps = {
    ui,
    editor,
    log,
    remember: async (id, jam) => ctx.globalState.update(studioJamKey(id), jam),
    signedIn: async (url) => {
      const a = auths.authFor(url);
      const s = (await a.session(url)) ?? (await signInWithProgress(url));
      await a.syncTokenFile(s);
      return { api: new JamApi(url, s.token, (...x) => fetch(...x)), url };
    },
    ssh: (api, url, studio) =>
      ensureSsh(
        {
          api,
          jamUrl: url,
          ...(url === auths.defaultUrl() ? {} : { app: appFor(url, auths.defaultUrl()) }),
          cliPath: jamSettings().cliPath,
          env: process.env,
          home: os.homedir(),
          platform: process.platform,
          run,
          now: () => new Date(),
        },
        studio,
      ),
  };

  const forget = guard(async () => {
    const home = os.homedir();
    let studio = studioFromAuthority(ui.windowAuthority());
    if (!studio) {
      const text = await fsp.readFile(sshConfigFile(home), "utf8").catch(() => "");
      const items = listJamStudios(text).map((label) => ({ label }));
      studio = (await ui.pick(items, "Forget the host key of which studio?"))?.label;
    }
    if (!studio) return;
    if (!SESSION_ID_RE.test(studio)) throw new Error(`${studio} isn't a Jam studio id`);
    const msg = `Forget the pinned host key of jam-${studio}? Do this after the studio was upgraded and Remote-SSH reports the host identification changed.`;
    if ((await ui.info(msg, "Forget")) !== "Forget") return;
    const keygen = await findSshKeygen(process.env.PATH ?? "");
    if (keygen instanceof Error) throw keygen;
    await forgetHostKey(`jam-${studio}`, knownHostsFile(home), keygen, run);
    void vscode.window.showInformationMessage(`Forgot the host key of jam-${studio}.`);
  });

  // --- Updates: Jam serves the extension it was released with (update.ts).
  // A studio window asks its Jam; any other window the first listed Jam it
  // is signed in to. ---
  const updateJam = async (): Promise<{ url: string; token: string } | undefined> => {
    const w = windowJam();
    for (const url of w ? [w] : jams().list) {
      const s = await auths.authFor(url).session(url);
      if (s) return { url, token: s.token };
    }
    return undefined;
  };
  const updateLock = new Lock({
    dir: vscode.Uri.joinPath(ctx.globalStorageUri, "locks").fsPath,
    sleep: (ms) => new Promise((r) => setTimeout(r, ms)),
    now: Date.now,
    fs: fsp,
    onError: (e) => log(`update: the lock failed, so this window offers every update: ${e instanceof Error ? e.message : String(e)}`),
  });
  const updater = new Updater({
    version: String((ctx.extension?.packageJSON as { version?: unknown } | undefined)?.version ?? "0.0.0"),
    session: updateJam,
    fetch: (...a) => fetch(...a),
    claim: (id) => updateLock.claim(id, vscode.window.state.focused),
    state: ctx.globalState,
    ask: (m, ...a) => vscode.window.showInformationMessage(m, ...a),
    install: async (vsix, version) => {
      const dir = vscode.Uri.joinPath(ctx.globalStorageUri, "updates");
      await fsp.mkdir(dir.fsPath, { recursive: true });
      const f = vscode.Uri.joinPath(dir, `jam-vscode_${version}.vsix`);
      await fsp.writeFile(f.fsPath, vsix);
      await vscode.commands.executeCommand("workbench.extensions.installExtension", f);
    },
    reload: () => vscode.commands.executeCommand("workbench.action.reloadWindow"),
    log,
    now: Date.now,
    setInterval,
    clearInterval: (h) => clearInterval(h as ReturnType<typeof setInterval>),
  });
  updater.start();
  ctx.subscriptions.push({ dispose: () => updater.dispose() });

  const reg = (id: string, cb: (...a: unknown[]) => unknown) => ctx.subscriptions.push(vscode.commands.registerCommand(id, cb));
  reg(
    "jam.signIn",
    guard(async () => {
      const url = await pickJam("Sign in to which Jam?");
      if (url) await signInTo(url);
    }),
  );
  reg(
    "jam.signOut",
    guard(async () => {
      const url = await pickJam("Sign out of which Jam?");
      if (url) await auths.authFor(url).signOut();
    }),
  );
  reg(
    "jam.openSession",
    guard(async () => {
      const url = await pickJam("Open a session of which Jam?");
      if (url) await pickSession(openDeps, url);
    }),
  );
  reg("jam.forgetHostKey", forget);

  ctx.subscriptions.push(
    vscode.window.registerUriHandler({
      handleUri(uri) {
        const r = route(uri.path, uri.query);
        if (r.kind === "auth") {
          if (!auths.handleCallback(r.query)) void vscode.window.showWarningMessage("Jam: no sign-in is waiting for that link.");
        } else if (r.kind === "bad") {
          void vscode.window.showWarningMessage(`Jam: ${r.reason}`);
        } else {
          // A link names its Jam (jam=); one without is for jam.url. A Jam
          // that isn't listed opens nothing.
          const j = r.jam ? normalizeJamUrl(r.jam) : defaultJam();
          if (r.jam && (j instanceof Error || !jams().list.includes(j))) {
            const msg = `Jam: that link is for ${r.jam}, which isn't in jam.url or jam.urls. Add it to jam.urls to open its sessions.`;
            void vscode.window.showWarningMessage(msg, "Open Settings").then((a) => {
              if (a === "Open Settings") void vscode.commands.executeCommand("workbench.action.openSettings", "jam.urls");
            });
            return;
          }
          void guard(async () => {
            if (j instanceof Error) throw j;
            await openSession(openDeps, j, r.id);
          })();
        }
      },
    }),
  );
}
