import { readFileSync } from "node:fs";
import { join } from "node:path";
import { describe, expect, it } from "vitest";
import * as vscode from "vscode";
import { activate } from "../src/extension";
import { fakeContext, mock } from "./vscode";

const pkg = JSON.parse(readFileSync(join(__dirname, "..", "package.json"), "utf8"));

describe("the manifest", () => {
  it("scopes every setting to the application, so a workspace can't set them (Review Focus 1)", () => {
    const props = pkg.contributes.configuration.properties;
    expect(Object.keys(props).sort()).toEqual(["jam.cliPath", "jam.url", "jam.urls"]);
    expect(props["jam.urls"].scope).toBe("application");
    for (const k of ["jam.url", "jam.cliPath"]) {
      expect(props[k].scope).toBe("application");
      expect(props[k].type).toBe("string");
      expect(props[k].default).toBe("");
    }
  });

  it("is the UI-side aethons.jam extension for VS Code 1.105+", () => {
    expect(pkg.extensionKind).toEqual(["ui"]);
    expect(pkg.publisher).toBe("aethons");
    expect(pkg.name).toBe("jam");
    expect(pkg.displayName).toBe("Jam");
    expect(pkg.engines.vscode).toBe("^1.105.0");
    expect(pkg.main).toBe("./dist/extension.js");
    expect(pkg.activationEvents).toEqual(["onUri", "onStartupFinished"]);
    expect(pkg.icon).toBe("media/icon.png");
  });

  it("contributes the four commands, each registered by activate, and no views or menus", () => {
    mock.reset();
    activate(fakeContext());
    const registered = (vscode.commands.registerCommand as unknown as { mock: { calls: unknown[][] } }).mock.calls.map((c) => c[0] as string);
    const ids = pkg.contributes.commands.map((c: { command: string }) => c.command);
    expect(ids.sort()).toEqual(["jam.forgetHostKey", "jam.openSession", "jam.signIn", "jam.signOut"]);
    expect(registered.sort()).toEqual(ids);
    expect(Object.keys(pkg.contributes).sort()).toEqual(["commands", "configuration"]);
  });

  it("jam.urls is an application-scoped list of more Jams", () => {
    expect(pkg.contributes.configuration.properties["jam.urls"]).toEqual({
      type: "array",
      items: { type: "string" },
      default: [],
      scope: "application",
      markdownDescription: expect.any(String),
    });
  });

  // vsce applies every "!" after every exclusion, so "!dist/**" would also
  // ship the .vsix being written into dist/: name what dist/ ships instead.
  it(".vscodeignore ships the extension bundle and media/**, not an old .vsix", () => {
    const lines = readFileSync(join(__dirname, "..", ".vscodeignore"), "utf8").split("\n").map((l) => l.trim()).filter(Boolean);
    expect(lines).toEqual(["**", "!dist/extension.js", "!media/**", "!package.json", "!README.md"]);
  });
});
