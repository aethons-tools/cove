import { describe, expect, it } from "vitest";
import { vscodeLink, vscodiumLink } from "./vscode";

describe("vscodeLink", () => {
  it("names the session and the Jam, URL-encoded", () => {
    expect(vscodeLink("ses_1", "https://jam.example.com")).toBe(
      "vscode://aethons.jam/session/ses_1?jam=https%3A%2F%2Fjam.example.com");
    expect(vscodiumLink("ses/1", "http://localhost:8080")).toBe(
      "vscodium://aethons.jam/session/ses%2F1?jam=http%3A%2F%2Flocalhost%3A8080");
  });

  it("defaults the Jam to this app's origin", () => {
    expect(vscodeLink("ses_1")).toBe(`vscode://aethons.jam/session/ses_1?jam=${encodeURIComponent(location.origin)}`);
  });
});
