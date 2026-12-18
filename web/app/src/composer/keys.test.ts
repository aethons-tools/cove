import { afterEach, describe, expect, it, vi } from "vitest";
import { hint, isDraftKey, isModeKey, isPasteAsCodeKey, isSendKey, loadMode, modeKeyLabel, onModeChange, saveMode } from "./keys";

const k = (o: Partial<{ key: string; code: string; metaKey: boolean; ctrlKey: boolean; shiftKey: boolean; altKey: boolean; isComposing: boolean; keyCode: number }>) =>
  ({ key: "", code: "", metaKey: false, ctrlKey: false, shiftKey: false, altKey: false, isComposing: false, ...o });

describe("keys", () => {
  afterEach(() => { vi.restoreAllMocks(); });
  it("sends on Cmd+Enter (Mac) / Ctrl+Enter (elsewhere) in both modes", () => {
    for (const mode of ["quick", "document"] as const) {
      expect(isSendKey(k({ key: "Enter", metaKey: true }), true, mode)).toBe(true);
      expect(isSendKey(k({ key: "Enter", ctrlKey: true }), true, mode)).toBe(false);
      expect(isSendKey(k({ key: "Enter", ctrlKey: true }), false, mode)).toBe(true);
      expect(isSendKey(k({ key: "Enter", metaKey: true }), false, mode)).toBe(false);
      expect(isSendKey(k({ key: "Enter", ctrlKey: true, shiftKey: true }), false, mode)).toBe(false);
      expect(isSendKey(k({ key: "Enter", ctrlKey: true, isComposing: true }), false, mode)).toBe(false);
    }
  });
  it("sends on a bare Enter in quick mode only, never Shift+Enter", () => {
    expect(isSendKey(k({ key: "Enter" }), false, "quick")).toBe(true);
    expect(isSendKey(k({ key: "Enter" }), true, "quick")).toBe(true);
    expect(isSendKey(k({ key: "Enter" }), false, "document")).toBe(false);
    expect(isSendKey(k({ key: "Enter", shiftKey: true }), false, "quick")).toBe(false);
    expect(isSendKey(k({ key: "Enter", altKey: true }), false, "quick")).toBe(false);
  });
  it("never sends or switches mid-composition", () => {
    expect(isSendKey(k({ key: "Enter", isComposing: true }), false, "quick")).toBe(false);
    expect(isSendKey(k({ key: "Enter", keyCode: 229 }), false, "quick")).toBe(false);
    expect(isModeKey(k({ key: "Enter", ctrlKey: true, shiftKey: true, isComposing: true }), false)).toBe(false);
    expect(isModeKey(k({ key: "Insert", isComposing: true }), false)).toBe(false);
    expect(isModeKey(k({ key: "Help", code: "Insert", isComposing: true }), true)).toBe(false);
    expect(isModeKey(k({ key: "Help", code: "Insert", keyCode: 229 }), true)).toBe(false);
  });
  it("switches modes on Cmd+Shift+Enter (Mac) / Ctrl+Shift+Enter (elsewhere) or Insert", () => {
    expect(isModeKey(k({ key: "Enter", metaKey: true, shiftKey: true }), true)).toBe(true);
    expect(isModeKey(k({ key: "Enter", ctrlKey: true, shiftKey: true }), false)).toBe(true);
    expect(isModeKey(k({ key: "Enter", ctrlKey: true, shiftKey: true }), true)).toBe(false);
    expect(isModeKey(k({ key: "Enter", shiftKey: true }), false)).toBe(false);
    expect(isModeKey(k({ key: "Insert" }), false)).toBe(true);
    expect(isModeKey(k({ key: "Insert", shiftKey: true }), false)).toBe(false); // Shift+Insert pastes
  });
  it("switches modes on a Mac's Ins key, reported as Help or by its code", () => {
    expect(isModeKey(k({ key: "Help", code: "Insert" }), true)).toBe(true);
    expect(isModeKey(k({ key: "Help" }), true)).toBe(true);
    expect(isModeKey(k({ key: "Unidentified", code: "Insert" }), true)).toBe(true);
    for (const mod of ["shiftKey", "metaKey", "ctrlKey", "altKey"] as const) {
      expect(isModeKey(k({ key: "Help", code: "Insert", [mod]: true }), true)).toBe(false);
      expect(isModeKey(k({ key: "Unidentified", code: "Insert", [mod]: true }), true)).toBe(false);
    }
  });
  it("switches modes on Insert, Help or code Insert off a Mac too", () => {
    expect(isModeKey(k({ key: "Help", code: "Insert" }), false)).toBe(true);
    expect(isModeKey(k({ key: "Help" }), false)).toBe(true);
    expect(isModeKey(k({ key: "Unidentified", code: "Insert" }), false)).toBe(true);
    for (const mod of ["shiftKey", "metaKey", "ctrlKey", "altKey"] as const) {
      expect(isModeKey(k({ key: "Insert", [mod]: true }), false)).toBe(false);
      expect(isModeKey(k({ key: "Help", code: "Insert", [mod]: true }), false)).toBe(false);
    }
  });
  it("keeps the mode in localStorage, quick unless saved otherwise", () => {
    localStorage.clear();
    expect(loadMode()).toBe("quick");
    saveMode("document");
    expect(localStorage.getItem("jam-composer-mode")).toBe("document");
    expect(loadMode()).toBe("document");
    localStorage.setItem("jam-composer-mode", "fancy");
    expect(loadMode()).toBe("quick");
  });
  it("falls back to quick when localStorage throws", () => {
    vi.spyOn(Storage.prototype, "getItem").mockImplementation(() => { throw new DOMException("denied", "SecurityError"); });
    vi.spyOn(Storage.prototype, "setItem").mockImplementation(() => { throw new DOMException("full", "QuotaExceededError"); });
    expect(() => saveMode("document")).not.toThrow();
    expect(loadMode()).toBe("quick");
  });
  it("follows a mode saved in another tab", () => {
    localStorage.clear();
    const got: string[] = [];
    const off = onModeChange((m) => got.push(m));
    localStorage.setItem("jam-composer-mode", "document");
    window.dispatchEvent(new StorageEvent("storage", { key: "jam-composer-mode", newValue: "document" }));
    window.dispatchEvent(new StorageEvent("storage", { key: "me-other" }));
    // A null key is storage cleared in another tab: back to quick.
    localStorage.clear();
    window.dispatchEvent(new StorageEvent("storage", { key: null }));
    off();
    window.dispatchEvent(new StorageEvent("storage", { key: "jam-composer-mode" }));
    expect(got).toEqual(["document", "quick"]);
  });
  it("pastes as code on Shift+Cmd+V / Shift+Ctrl+V", () => {
    expect(isPasteAsCodeKey(k({ code: "KeyV", shiftKey: true, metaKey: true }), true)).toBe(true);
    expect(isPasteAsCodeKey(k({ code: "KeyV", shiftKey: true, ctrlKey: true }), false)).toBe(true);
    expect(isPasteAsCodeKey(k({ code: "KeyV", ctrlKey: true }), false)).toBe(false);
    expect(isPasteAsCodeKey(k({ code: "KeyV", shiftKey: true, ctrlKey: true, altKey: true }), false)).toBe(false);
  });
  it("pushes/pops drafts on Cmd/Ctrl+↓/↑", () => {
    expect(isDraftKey(k({ key: "ArrowDown", metaKey: true }), true)).toBe("push");
    expect(isDraftKey(k({ key: "ArrowUp", ctrlKey: true }), false)).toBe("pop");
    expect(isDraftKey(k({ key: "ArrowUp", ctrlKey: true, shiftKey: true }), false)).toBeNull();
  });
  it("labels the keys for the platform", () => {
    expect(hint(true, "quick")).toBe("↵ sends · ⇧↵ adds a line · ⇧⌘V pastes as code · ⌘↓ stacks a draft");
    expect(hint(true, "document")).toBe("↵ adds a line · ⌘↵ sends · ⇧⌘V pastes as code · ⌘↓ stacks a draft");
    expect(hint(false, "quick")).toBe("Enter sends · Shift+Enter adds a line · ⇧Ctrl+V pastes as code · Ctrl+↓ stacks a draft");
    expect(hint(false, "document")).toBe("Enter adds a line · Ctrl+Enter sends · ⇧Ctrl+V pastes as code · Ctrl+↓ stacks a draft");
    expect(modeKeyLabel(true)).toBe("⌘⇧↵, or Insert (help)");
    expect(modeKeyLabel(false)).toBe("Ctrl+Shift+Enter, or Insert");
  });
});
