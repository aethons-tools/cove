import type { Plugin } from "vite";

// excalidrawUnload moves Excalidraw's window "unload" listener (it only blurs
// the editor) to "pagehide": Chrome deprecates unload, and from Chrome 159 a
// page may not register it at all (a permissions-policy violation). An
// Excalidraw upgrade can't silently bring it back: the build fails if
// Excalidraw is in the build but the listener wasn't rewritten exactly once
// (it changed shape or moved), so this plugin must be updated or dropped.
const UNLOAD = /\(window,\s*"unload"(\s*\/\* UNLOAD \*\/)?,(\s*)this\.onUnload\b/g;

export function excalidrawUnload(): Plugin {
  let excalidraw = false;
  let rewrote = 0;
  return {
    name: "jam-excalidraw-unload",
    transform(code, id) {
      if (!id.includes("@excalidraw/excalidraw")) return null;
      excalidraw = true;
      if (!code.includes('"unload"')) return null;
      const out = code.replace(UNLOAD, (_, __, sp: string) => {
        rewrote++;
        return `(window,"pagehide",${sp}this.onUnload`;
      });
      return out === code ? null : { code: out, map: null };
    },
    generateBundle() {
      if (excalidraw && rewrote !== 1) this.error(`excalidrawUnload: rewrote ${rewrote} unload listeners, want 1 (did Excalidraw change how it listens for unload?)`);
    },
  };
}
