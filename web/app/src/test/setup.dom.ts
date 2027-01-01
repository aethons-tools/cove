import { cleanup as cleanupRendered, configure } from "@testing-library/react";
import { notifications } from "@mantine/notifications";

// The DOM half of setup.ts, loaded only when a document exists.

// Mantine reads these. jsdom has no ResizeObserver, and its own matchMedia
// (31.3+) matches queries against a 1024px window; the tests expect no query
// to match (files that need one stub it themselves), so replace it.
window.matchMedia = ((query: string) => ({
  matches: false, media: query, onchange: null,
  addListener: () => {}, removeListener: () => {},
  addEventListener: () => {}, removeEventListener: () => {}, dispatchEvent: () => false,
})) as typeof window.matchMedia;
globalThis.ResizeObserver ??= class { observe() {} unobserve() {} disconnect() {} };
// Lexical (the Books view's page editor) reads a selection's rectangles;
// jsdom's Range has none.
Range.prototype.getBoundingClientRect ??= () => new DOMRect();
Range.prototype.getClientRects ??= () => [] as unknown as DOMRectList;
// Mantine's autosizing Textarea listens for font loads; jsdom has no FontFaceSet.
if (!("fonts" in document)) {
  Object.defineProperty(document, "fonts", { value: { addEventListener: () => {}, removeEventListener: () => {} } });
}

// findBy*/waitFor wait up to 5 s: a file's first render (cold imports) can
// pass 1 s while the whole suite runs in parallel.
configure({ asyncUtilTimeout: 5000 });

// Notifications live in a global store: a persistent one (a refusal) would
// otherwise carry into the next test.
export function cleanup() {
  cleanupRendered();
  notifications.clean();
  document.getElementById("jam-bootstrap")?.remove();
}
