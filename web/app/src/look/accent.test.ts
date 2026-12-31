import { afterEach, describe, expect, it } from "vitest";
import { ACCENT_KEY, ACCENTS, accentSwatch, applyAccent, savedAccent } from "./accent";

describe("accent", () => {
  afterEach(() => {
    localStorage.clear();
    delete document.documentElement.dataset.accent;
  });

  it("is jam when none is saved", () => {
    expect(savedAccent()).toBe("jam");
  });

  it("is jam when the saved one is unknown", () => {
    localStorage.setItem(ACCENT_KEY, "chartreuse");
    expect(savedAccent()).toBe("jam");
  });

  it("puts the saved accent on <html>", () => {
    localStorage.setItem(ACCENT_KEY, "petrol");
    applyAccent();
    expect(document.documentElement.dataset.accent).toBe("petrol");
  });
});

describe("accentSwatch", () => {
  it("is each accent's --accent from tokens.css", () => {
    for (const a of ACCENTS) expect(accentSwatch(a.id), a.id).toMatch(/^light-dark\(/);
    expect(accentSwatch("jam")).not.toBe(accentSwatch("petrol"));
  });
});
