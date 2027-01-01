// The model's colours (the spec's Scene), as tokens of the look (src/look/tokens.css), so it follows the person's
// scheme: the project's own districts lightest, the systems it talks to and the lot a step darker, the ground the
// page's. In dark, the slabs are lifted well off the ground so their shaded sides still read.
export const WHITE = "light-dark(var(--surface), var(--control-hover))";
export const GREY = "var(--control)";
export const GROUND = "var(--bg)";

// INK is a label's colour on an own slab, on an outside one, and when its
// district is selected.
export const INK = { own: "var(--dim)", outside: "var(--chip-text)", selected: "var(--link)" };
// TEXT is a label's letter height, in world units, where its name fits.
export const TEXT = 0.3;
