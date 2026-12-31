// A small stand-in for the `vscode` module (vitest aliases "vscode" here):
// each API the extension touches is a vi.fn whose calls tests inspect.
// mock.reset() clears the calls and the fake state between tests.
import { mkdtempSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { vi } from "vitest";
import type * as vs from "vscode";

const disposable = () => ({ dispose: () => {} });

type Answer = string | undefined;

// mock is the fake state the stand-in reads and records.
export const mock = {
  config: {} as Record<string, unknown>, // "<section>.<key>" → value (global)
  answers: [] as Answer[], // queued replies to show*Message, in order
  pick: undefined as unknown, // the next showQuickPick reply
  commands: new Map<string, (...a: unknown[]) => unknown>(),
  uriHandler: undefined as undefined | { handleUri(u: unknown): unknown },
  output: [] as string[], // lines appended to any output channel
  contexts: [] as { subscriptions: { dispose(): unknown }[] }[], // fakeContexts since the last reset
  reset() {
    // The previous test's extension stops: its update timer no longer runs.
    for (const c of mock.contexts.splice(0)) for (const d of c.subscriptions.splice(0)) d.dispose();
    mock.output = [];
    mock.config = {};
    mock.answers = [];
    mock.pick = undefined;
    mock.commands.clear();
    mock.uriHandler = undefined;
    window.state.focused = true;
    workspace.workspaceFolders = undefined;
    workspace.workspaceFile = undefined;
    env.uriScheme = "vscode";
    for (const f of fns) f.mockClear();
  },
};

const message = () => vi.fn(async (..._a: unknown[]) => mock.answers.shift());

export const window = {
  showInformationMessage: message(),
  showWarningMessage: message(),
  showErrorMessage: message(),
  showQuickPick: vi.fn(async (..._a: unknown[]) => mock.pick),
  withProgress: vi.fn(async (_o: unknown, task: (p: unknown, t: unknown) => Promise<unknown>) =>
    task({ report: () => {} }, { isCancellationRequested: false, onCancellationRequested: () => disposable() })),
  registerUriHandler: vi.fn((h: { handleUri(u: unknown): unknown }) => {
    mock.uriHandler = h;
    return disposable();
  }),
  createOutputChannel: vi.fn((name: string) => ({
    name,
    appendLine: (l: string) => void mock.output.push(l),
    append: (l: string) => void mock.output.push(l),
    show: () => {},
    clear: () => {},
    dispose: () => {},
  })),
  state: { focused: true },
};

export const commands = {
  registerCommand: vi.fn((id: string, cb: (...a: unknown[]) => unknown) => {
    mock.commands.set(id, cb);
    return disposable();
  }),
  executeCommand: vi.fn(async (..._a: unknown[]) => undefined),
};

export const env = {
  uriScheme: "vscode",
  openExternal: vi.fn(async (_u: unknown) => true),
};

export enum ConfigurationTarget { Global = 1, Workspace = 2, WorkspaceFolder = 3 }
export enum ProgressLocation { SourceControl = 1, Window = 10, Notification = 15 }

export const workspace = {
  workspaceFolders: undefined as undefined | { uri: { scheme: string; authority: string; toString?(): string }; name?: string }[],
  workspaceFile: undefined as undefined | { scheme: string; authority: string; path: string },
  getConfiguration: vi.fn((section: string) => ({
    get: (key: string) => mock.config[`${section}.${key}`],
    inspect: (key: string) => ({ key: `${section}.${key}`, globalValue: mock.config[`${section}.${key}`] }),
    update: vi.fn(async (key: string, v: unknown) => { mock.config[`${section}.${key}`] = v; }),
  })),
};

export const extensions = { getExtension: vi.fn((_id: string) => undefined as unknown) };

type FakeUri = { scheme: string; authority: string; path: string; query: string; fsPath: string; toString(): string };

// Uri.parse keeps the parts the extension reads.
export const Uri = {
  parse: (s: string): FakeUri => {
    const u = new URL(s);
    const path = decodeURIComponent(u.pathname);
    return { scheme: u.protocol.slice(0, -1), authority: u.host, path: u.pathname, query: u.search.slice(1), fsPath: path, toString: () => s };
  },
  file: (fsPath: string): FakeUri => Uri.parse(`file://${fsPath.split("/").map(encodeURIComponent).join("/")}`),
  from: (c: { scheme: string; authority?: string; path?: string }): FakeUri => Uri.parse(`${c.scheme}://${c.authority ?? ""}${c.path ?? ""}`),
  joinPath: (base: FakeUri, ...segs: string[]): FakeUri => {
    const path = [base.path.replace(/\/+$/, ""), ...segs].join("/");
    return Uri.parse(`${base.scheme}://${base.authority}${path}`);
  },
};

const fns = [
  window.showInformationMessage, window.showWarningMessage, window.showErrorMessage, window.showQuickPick,
  window.withProgress, window.createOutputChannel, window.registerUriHandler,
  commands.registerCommand, commands.executeCommand,
  env.openExternal, workspace.getConfiguration, extensions.getExtension,
];

// fakeContext is an ExtensionContext with in-memory secrets and globalState,
// and global storage in a temp dir (or the given one, shared like two windows').
export function fakeContext(globalStorage?: string): vs.ExtensionContext & { secretValues: Map<string, string>; state: Map<string, unknown> } {
  const storage = globalStorage ?? mkdtempSync(join(tmpdir(), "jamstore-"));
  const secretValues = new Map<string, string>();
  const state = new Map<string, unknown>();
  const workspaceValues = new Map<string, unknown>();
  const ctx = {
    subscriptions: [] as { dispose(): unknown }[],
    extensionUri: Uri.parse("file:///ext"),
    globalStorageUri: Uri.parse(`file://${storage}`),
    secretValues,
    state,
    secrets: {
      get: async (k: string) => secretValues.get(k),
      store: async (k: string, v: string) => { secretValues.set(k, v); },
      delete: async (k: string) => { secretValues.delete(k); },
      onDidChange: () => disposable(),
    },
    globalState: {
      get: (k: string) => state.get(k),
      update: async (k: string, v: unknown) => {
        if (v === undefined) state.delete(k);
        else state.set(k, v);
      },
      keys: () => [...state.keys()],
    },
    workspaceState: {
      get: (k: string) => workspaceValues.get(k),
      update: async (k: string, v: unknown) => {
        if (v === undefined) workspaceValues.delete(k);
        else workspaceValues.set(k, v);
      },
      keys: () => [...workspaceValues.keys()],
    },
  };
  mock.contexts.push(ctx);
  return ctx as unknown as vs.ExtensionContext & { secretValues: Map<string, string>; state: Map<string, unknown> };
}
