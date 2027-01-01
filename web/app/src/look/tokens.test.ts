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

// Mix is a token's color-mix(in srgb, var(--<of>) <pct>%, var(--surface)).
type Mix = { of: string; pct: number };

// soft reads a rule's "--accent-soft: light-dark(color-mix(...), color-mix(...))".
function soft(body: string): { light: Mix; dark: Mix } | undefined {
  const mix = String.raw`color-mix\(\s*in srgb,\s*var\((--[\w-]+)\)\s*([\d.]+)%,\s*var\(--surface\)\s*\)`;
  const m = body.match(new RegExp(String.raw`--accent-soft:\s*light-dark\(\s*${mix}\s*,\s*${mix}\s*\)`));
  return m ? { light: { of: m[1]!, pct: +m[2]! }, dark: { of: m[3]!, pct: +m[4]! } } : undefined;
}

// mixed is color-mix(in srgb, a <pct>%, b) as #rrggbb.
function mixed(a: string, b: string, pct: number): string {
  return "#" + [1, 3, 5].map((i) => {
    const c = (parseInt(a.slice(i, i + 2), 16) * pct + parseInt(b.slice(i, i + 2), 16) * (100 - pct)) / 100;
    return Math.round(c).toString(16).padStart(2, "0");
  }).join("");
}

describe("tokens.css", () => {
  it("has the surfaces the accents are checked on", () => {
    expect(neutral.get("--surface")).toEqual({ light: "#ffffff", dark: "#17121a" });
    expect(neutral.get("--panel")).toEqual({ light: "#fbfafc", dark: "#1d1a22" });
  });

  describe.each(ACCENTS.map((a) => a.id))("accent %s", (id) => {
    const accent = declarations(rule(`:root[data-accent="${id}"]`));

    it("applies to an element with data-accent too (a swatch)", () => {
      expect(declarations(rule(`[data-accent="${id}"]`))).toEqual(accent);
    });
    const get = (name: string): Pair => {
      const v = accent.get(name);
      if (!v) throw new Error(`${id} has no ${name}`);
      return v;
    };

    it.each(["light", "dark"] as const)("reads at 4.5:1 in %s", (scheme) => {
      const mix = (soft(rule(`:root[data-accent="${id}"]`)) ?? soft(rule(":root")))?.[scheme];
      if (!mix) throw new Error(`${id} has no --accent-soft`);
      const of = accent.get(mix.of) ?? neutral.get(mix.of);
      if (!of) throw new Error(`${id}'s --accent-soft mixes an unknown ${mix.of}`);
      const accentSoft = mixed(of[scheme], neutral.get("--surface")![scheme], mix.pct);
      const pairs: [string, string, string][] = [
        ["--on-accent on --accent", get("--on-accent")[scheme], get("--accent")[scheme]],
        ["--accent-text on --surface", get("--accent-text")[scheme], neutral.get("--surface")![scheme]],
        ["--accent-text on --panel", get("--accent-text")[scheme], neutral.get("--panel")![scheme]],
        ["--accent-text on --accent-soft", get("--accent-text")[scheme], accentSoft],
      ];
      for (const [what, fg, bg] of pairs) {
        expect(contrast(fg, bg), `${id} ${scheme}: ${what}`).toBeGreaterThanOrEqual(4.5);
      }
    });
  });
});

// HOLDERS are the files that may hold hex colors: the tokens, Mantine's Jam
// magenta palette (jam.ts), and this test, which pins token values.
const holders = (path: string) => ["./tokens.css", "./jam.ts", "./tokens.test.ts"].includes(path);

// PULL_REQUESTS are the pull request numbers the mock data's prose and the
// tests name, which read as digit-only hex colors.
const PULL_REQUESTS: Record<string, string[]> = {
  "../shots/mocks.ts": ["#212", "#218", "#231", "#318"],
  "../session/SessionView.test.tsx": ["#472"],
  "../work/WorkPage.test.tsx": ["#741", "#745"],
};

// hexColors is the hex colors in a file's text: # and 3, 4, 6, or 8 hex
// digits, not after a word, a path, or an entity (vscode#343489, &#039;).
// In CSS, only declarations count, outside url(): not an id selector or a
// fragment. A pull request a file names (#741) is exempt only through
// PULL_REQUESTS.
function hexColors(path: string, text: string): string[] {
  const scanned = path.endsWith(".css")
    ? [...text.replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/\{([^{}]*)\}/g)].map((m) => m[1]!.replace(/url\([^)]*\)/g, "")).join("\n")
    : text;
  const found = [...scanned.matchAll(/(?<![\w&/#-])#(?:[0-9a-f]{8}|[0-9a-f]{6}|[0-9a-f]{3,4})(?![\w-])/gi)].map((m) => m[0]);
  const prose = PULL_REQUESTS[path] ?? [];
  return found.filter((h) => !prose.includes(h));
}

describe("the app's colors", () => {
  it("finds hex colors", () => {
    expect(hexColors("a.css", "a { color: #000; border: 1px solid #12345678 }")).toEqual(["#000", "#12345678"]);
    expect(hexColors("a.css", "#add { fill: url(#fade); } /* #fff */")).toEqual([]);
    expect(hexColors("a.ts", 'const c = "#fff", d = "#2f9e44", e = "#000000", f = "#333", g = `1px solid #999`;'))
      .toEqual(["#fff", "#2f9e44", "#000000", "#333", "#999"]);
    expect(hexColors("a.ts", 'url: "x/pull/218#review", vscode#343489, &#039;')).toEqual([]);
    expect(hexColors("a.test.tsx", 'name: "#741", bg: "#212", color: "#333333"')).toEqual(["#741", "#212", "#333333"]);
    expect(hexColors("../shots/mocks.ts", 'text: "Merge PR #212?", color: "#333"')).toEqual(["#333"]);
  });

  it("are tokens: no file holds a hex color but tokens.css and jam.ts", () => {
    const paths = Object.keys(sources);
    // The test config hands over a CSS file's raw text, not an empty module.
    expect(sources["../panes/look.css"]).toContain(".jam-look");
    expect(sources["../status/statuses.ts"]).toContain("STATUS");
    const held = paths
      .filter((p) => !holders(p))
      .flatMap((p) => hexColors(p, sources[p]!).map((h) => `${p}: ${h}`));
    expect(held).toEqual([]);
  });
});
