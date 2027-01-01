import { afterEach, describe, expect, it } from "vitest";
import { ACCENT_KEY, applyAccent, savedAccent, watchAccent } from "./accent";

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

  it("applies an accent another tab saves", () => {
    const seen: string[] = [];
    const stop = watchAccent((id) => seen.push(id));
    localStorage.setItem(ACCENT_KEY, "ocean");
    window.dispatchEvent(new StorageEvent("storage", { key: ACCENT_KEY, newValue: "ocean", storageArea: localStorage }));
    expect(document.documentElement.dataset.accent).toBe("ocean");
    expect(seen).toEqual(["ocean"]);
    window.dispatchEvent(new StorageEvent("storage", { key: "other", newValue: "x", storageArea: localStorage }));
    expect(seen).toEqual(["ocean"]);
    stop();
    localStorage.setItem(ACCENT_KEY, "tomato");
    window.dispatchEvent(new StorageEvent("storage", { key: ACCENT_KEY, newValue: "tomato", storageArea: localStorage }));
    expect(document.documentElement.dataset.accent).toBe("ocean");
  });
});
