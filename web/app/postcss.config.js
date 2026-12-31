import preset from "postcss-preset-mantine";
import lightDark from "postcss-preset-mantine/dist/postcss-light-dark.js";
import simpleVars from "postcss-simple-vars";

// The preset's light-dark() rewrite (a [data-mantine-color-scheme] ancestor)
// for every file but src/look/tokens.css, whose tokens are on :root, where
// no ancestor matches: there light-dark() stays native, resolved by
// color-scheme. It runs before the preset, whose mixins expand its output.
const lightDarkExceptTokens = {
  postcssPlugin: "light-dark-except-tokens",
  Once(root, helpers) {
    if (!/[\\/]look[\\/]tokens\.css$/.test(root.source?.input.file ?? "")) lightDark().Once(root, helpers);
  },
};

export default {
  plugins: [
    lightDarkExceptTokens,
    preset({ features: { lightDarkFunction: false } }),
    simpleVars({
      variables: { "mantine-breakpoint-xs": "36em", "mantine-breakpoint-sm": "48em", "mantine-breakpoint-md": "62em", "mantine-breakpoint-lg": "75em", "mantine-breakpoint-xl": "88em" },
    }),
  ],
};
