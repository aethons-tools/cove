import css from "./tokens.css?raw";

// The accents tokens.css defines, by <html data-accent>, in the Theme menu's order.
export const ACCENTS = [
  { id: "jam", name: "Jam magenta" },
  { id: "indigo", name: "Indigo" },
  { id: "ink", name: "Ink" },
  { id: "green", name: "Green" },
  { id: "ocean", name: "Ocean" },
  { id: "petrol", name: "Petrol" },
  { id: "tomato", name: "Tomato" },
] as const;

export type AccentId = (typeof ACCENTS)[number]["id"];

// ACCENT_KEY is the localStorage key the chosen accent's id is saved under.
export const ACCENT_KEY = "jam-accent";

const isAccent = (v: string | null): v is AccentId => ACCENTS.some((a) => a.id === v);

// savedAccent is the saved accent, or jam when none is saved or it is unknown.
export function savedAccent(): AccentId {
  let v: string | null = null;
  try {
    v = localStorage.getItem(ACCENT_KEY);
  } catch {
    // Storage blocked: the default.
  }
  return isAccent(v) ? v : "jam";
}

// applyAccent puts the accent on <html>, where tokens.css keys on it.
export function applyAccent(id: AccentId = savedAccent()): void {
  document.documentElement.dataset.accent = id;
}

// saveAccent applies the accent at once and saves it for the next load.
export function saveAccent(id: AccentId): void {
  applyAccent(id);
  try {
    localStorage.setItem(ACCENT_KEY, id);
  } catch {
    // Storage blocked: this page only.
  }
}

// accentSwatch is the accent's --accent as tokens.css writes it (a
// light-dark() pair), for the Theme menu's swatch of an accent not on <html>.
export function accentSwatch(id: AccentId): string | undefined {
  const sel = `:root[data-accent="${id}"]`;
  for (const m of css.replace(/\/\*[\s\S]*?\*\//g, "").matchAll(/([^{}]+)\{([^}]*)\}/g)) {
    if (!m[1]!.split(",").some((s) => s.trim() === sel)) continue;
    const v = /(?:^|;)\s*--accent:\s*([^;]+)/.exec(m[2]!);
    if (v) return v[1]!.trim();
  }
  return undefined;
}
