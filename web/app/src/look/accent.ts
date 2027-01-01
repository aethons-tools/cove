// The accents tokens.css defines, by data-accent (on <html>, or on an element
// such as a Theme menu swatch), in the Theme menu's order.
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

// watchAccent applies the accent another tab saves (a storage event: it never
// fires in the tab that saved it) and passes it to onChange. It answers the
// function that stops watching.
export function watchAccent(onChange?: (id: AccentId) => void): () => void {
  const listener = (e: StorageEvent) => {
    // A null key is the other tab clearing storage: back to the default.
    if (e.key !== ACCENT_KEY && e.key !== null) return;
    const id = savedAccent();
    applyAccent(id);
    onChange?.(id);
  };
  window.addEventListener("storage", listener);
  return () => window.removeEventListener("storage", listener);
}
