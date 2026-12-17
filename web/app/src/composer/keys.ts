type Keyish = { key: string; code: string; metaKey: boolean; ctrlKey: boolean; shiftKey: boolean; altKey: boolean; isComposing?: boolean; keyCode?: number };

// composing: an input method editor's key (Safari's composition-ending Enter
// has isComposing unset but keyCode 229); it never sends or switches modes.
const composing = (e: Keyish) => !!e.isComposing || e.keyCode === 229;

export const isMac = () => /Mac|iPhone|iPad/.test(navigator.platform);

// Mode is the composer's: quick (Enter sends) or document (Enter is a newline).
export type Mode = "quick" | "document";

// isSendKey: Cmd+Enter on a Mac, Ctrl+Enter elsewhere, and a bare Enter in
// quick mode; never with Shift or Alt, nor mid-composition (an IME's Enter
// commits the text).
export function isSendKey(e: Keyish, mac: boolean, mode: Mode): boolean {
  if (e.key !== "Enter" || e.shiftKey || e.altKey || composing(e)) return false;
  if (mode === "quick" && !e.metaKey && !e.ctrlKey) return true;
  return mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
}

// isModeKey: Cmd+Shift+Enter on a Mac, Ctrl+Shift+Enter elsewhere, or a bare
// Insert (a Mac browser reports that key as "Help", with code "Insert"); never
// mid-composition.
export function isModeKey(e: Keyish, mac: boolean): boolean {
  if (composing(e) || e.altKey) return false;
  if (e.key === "Insert" || e.key === "Help" || e.code === "Insert") return !e.shiftKey && !e.metaKey && !e.ctrlKey;
  const mod = mac ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
  return e.key === "Enter" && e.shiftKey && mod;
}

// isPasteAsCodeKey: the browsers' own paste-as-plain-text shortcut, so a real
// paste event (no permission prompt) follows.
export function isPasteAsCodeKey(e: Keyish, mac: boolean): boolean {
  return e.code === "KeyV" && e.shiftKey && (mac ? e.metaKey : e.ctrlKey && !e.altKey);
}

export function isDraftKey(e: Keyish, mac: boolean): "push" | "pop" | null {
  if (!(mac ? e.metaKey : e.ctrlKey) || e.shiftKey || e.altKey) return null;
  return e.key === "ArrowDown" ? "push" : e.key === "ArrowUp" ? "pop" : null;
}

// hint names the mode's keys, then paste-as-code's and the draft stack's.
export function hint(mac: boolean, mode: Mode): string {
  const enter = mac ? "↵" : "Enter", newline = mac ? "⇧↵" : "Shift+Enter", send = mac ? "⌘↵" : "Ctrl+Enter";
  const keys = mode === "quick" ? `${enter} sends · ${newline} adds a line` : `${enter} adds a line · ${send} sends`;
  return keys + (mac ? " · ⇧⌘V pastes as code · ⌘↓ stacks a draft" : " · ⇧Ctrl+V pastes as code · Ctrl+↓ stacks a draft");
}

// Older Apple keyboards label the Insert key "help".
export const modeKeyLabel = (mac: boolean) => mac ? "⌘⇧↵, or Insert (help)" : "Ctrl+Shift+Enter, or Insert";

// loadMode/saveMode keep the mode in localStorage, shared by every composer
// in the browser (in VS Code, per webview kind); onModeChange follows a
// change saved in another tab.
const modeKey = "jam-composer-mode";
export function loadMode(): Mode {
  try { return localStorage.getItem(modeKey) === "document" ? "document" : "quick"; } catch { return "quick"; }
}
export function saveMode(m: Mode): void {
  try { localStorage.setItem(modeKey, m); } catch { /* storage full or denied */ }
}
export function onModeChange(f: (m: Mode) => void): () => void {
  const h = (e: StorageEvent) => { if (e.key === modeKey || e.key === null) f(loadMode()); };
  window.addEventListener("storage", h);
  return () => window.removeEventListener("storage", h);
}
