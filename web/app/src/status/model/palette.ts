// The model's colours (the spec's Scene), as tokens of the look (src/look/tokens.css), so it follows the person's
// scheme: the project's own districts a step off the ground toward the light, the systems it talks to and the lot a
// step further, the ground the page's.
export const WHITE = "var(--panel)";
export const GREY = "var(--raised)";
export const GROUND = "var(--bg)";

// INK is a label's colour on an own slab, on an outside one, and when its
// district is selected.
export const INK = { own: "var(--dim)", outside: "var(--chip-text)", selected: "var(--link)" };
// TEXT is a label's letter height, in world units, where its name fits.
export const TEXT = 0.3;
