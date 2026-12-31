// @vitest-environment node
import { describe, expect, it } from "vitest";
import css from "./tokens.css?raw";
import { ACCENTS } from "./accent";

// sources is every CSS and TypeScript file under src/, by its path from here.
const sources = import.meta.glob<string>("../**/*.{css,ts,tsx}", { query: "?raw", import: "default", eager: true });

// pair is a token's light and dark values, from its light-dark(<light>, <dark>).
type Pair = { light: string; dark: string };

// declarations reads a rule's "--name: light-dark(a, b)" declarations.
function declarations(body: string): Map<string, Pair> {
  const out = new Map<string, Pair>();
  for (const m of body.matchAll(/(--[\w-]+):\s*light-dark\(\s*(#[0-9a-f]+)\s*,\s*(#[0-9a-f]+)\s*\)/gi)) {
    out.set(m[1]!, { light: m[2]!, dark: m[3]! });
  }
  return out;
}

// rule is the bodies of the rules whose selector lists include selector.
function rule(selector: string): string {
  const bodies = [...css.replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/([^{}]+)\{([^}]*)\}/g)]
    .filter((m) => m[1]!.split(",").some((s) => s.trim() === selector))
    .map((m) => m[2]!);
  if (!bodies.length) throw new Error(`tokens.css has no rule for ${selector}`);
  return bodies.join("\n");
}

// luminance is a #rrggbb color's WCAG relative luminance.
function luminance(hex: string): number {
  const [r, g, b] = [1, 3, 5].map((i) => {
    const c = parseInt(hex.slice(i, i + 2), 16) / 255;
    return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
  });
  return 0.2126 * r! + 0.7152 * g! + 0.0722 * b!;
}

function contrast(a: string, b: string): number {
  const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
  return (hi! + 0.05) / (lo! + 0.05);
}

const neutral = declarations(rule(":root"));

describe("tokens.css", () => {
  it("has the surfaces the accents are checked on", () => {
    for (const name of ["--surface", "--panel"]) {
      for (const v of Object.values(neutral.get(name) ?? {})) expect(v, name).toMatch(/^#[0-9a-f]{6}$/);
      expect(neutral.has(name), name).toBe(true);
    }
  });

  describe.each(ACCENTS.map((a) => a.id))("accent %s", (id) => {
    const accent = declarations(rule(`:root[data-accent="${id}"]`));
    const get = (name: string): Pair => {
      const v = accent.get(name);
      if (!v) throw new Error(`${id} has no ${name}`);
      return v;
    };

    it.each(["light", "dark"] as const)("reads at 4.5:1 in %s", (scheme) => {
      const pairs: [string, string, string][] = [
        ["--on-accent on --accent", get("--on-accent")[scheme], get("--accent")[scheme]],
        ["--accent-text on --surface", get("--accent-text")[scheme], neutral.get("--surface")![scheme]],
        ["--accent-text on --panel", get("--accent-text")[scheme], neutral.get("--panel")![scheme]],
      ];
      for (const [what, fg, bg] of pairs) {
        expect(contrast(fg, bg), `${id} ${scheme}: ${what}`).toBeGreaterThanOrEqual(4.5);
      }
    });
  });
});

// hexColors is the hex colors in a file's text: # and 3, 4, 6, or 8 hex
// digits, not after a word, a path, or an entity (vscode#343489, &#039;). In
// TypeScript, digits alone count only at 6 or 8: "#212" is a pull request.
function hexColors(path: string, text: string): string[] {
  const found = [...text.matchAll(/(?<![\w&/#-])#(?:[0-9a-f]{8}|[0-9a-f]{6}|[0-9a-f]{3,4})(?![\w-])/gi)].map((m) => m[0]);
  return path.endsWith(".css") ? found : found.filter((h) => /[a-f]/i.test(h) || h.length > 5);
}

describe("the app's colors", () => {
  it("finds hex colors", () => {
    expect(hexColors("a.css", "a { color: #000; border: 1px solid #12345678 }")).toEqual(["#000", "#12345678"]);
    expect(hexColors("a.ts", 'const c = "#fff", d = "#2f9e44", e = "#000000";')).toEqual(["#fff", "#2f9e44", "#000000"]);
    expect(hexColors("a.tsx", 'name: "#741", text: "Merge PR #212?", url: "x/pull/218#review", vscode#343489, &#039;')).toEqual([]);
  });

  it("are tokens: no file holds a hex color but tokens.css and src/vscode/", () => {
    const paths = Object.keys(sources);
    // The test config hands over a CSS file's raw text, not an empty module.
    expect(sources["../panes/look.css"]).toContain(".jam-look");
    expect(sources["../status/statuses.ts"]).toContain("STATUS");
    const held = paths
      .filter((p) => p !== "./tokens.css" && !p.startsWith("../vscode/"))
      .flatMap((p) => hexColors(p, sources[p]!).map((h) => `${p}: ${h}`));
    expect(held).toEqual([]);
  });
});
