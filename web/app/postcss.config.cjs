module.exports = {
  plugins: {
    // light-dark() stays native: src/look/tokens.css's tokens resolve by
    // color-scheme, which the preset's rewrite (a [data-mantine-color-scheme]
    // ancestor) can't express on :root.
    "postcss-preset-mantine": { features: { lightDarkFunction: false } },
    "postcss-simple-vars": {
      variables: { "mantine-breakpoint-xs": "36em", "mantine-breakpoint-sm": "48em", "mantine-breakpoint-md": "62em", "mantine-breakpoint-lg": "75em", "mantine-breakpoint-xl": "88em" },
    },
  },
};
