import type { Plugin } from "vite";

// dockviewUnload moves the empty "unload" listener Dockview adds to a popout
// window to "pagehide". The listener is only a probe: touching a window the
// host answered window.open with in its own JavaScript context throws, and
// Dockview then returns the group to the grid. Any event probes as well, and
// from Chrome 159 a page may not register unload at all (a
// permissions-policy violation). As with excalidrawUnload, the build fails
// if Dockview is in it but the listener wasn't rewritten exactly once.
const UNLOAD = /\bexternalWindow\.addEventListener\(\s*"unload"\s*,\s*\(\)\s*=>\s*\{\s*\}\s*\)/g;

export function dockviewUnload(): Plugin {
  let dockview = false;
  let rewrote = 0;
  return {
    name: "jam-dockview-unload",
    transform(code, id) {
      if (!id.includes("dockview-core")) return null;
      dockview = true;
      if (!code.includes('"unload"')) return null;
      const out = code.replace(UNLOAD, () => {
        rewrote++;
        return 'externalWindow.addEventListener("pagehide", () => {})';
      });
      return out === code ? null : { code: out, map: null };
    },
    generateBundle() {
      if (dockview && rewrote !== 1) this.error(`dockviewUnload: rewrote ${rewrote} unload listeners, want 1 (did Dockview change how it probes a popout window?)`);
    },
  };
}
