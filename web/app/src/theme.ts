import { createTheme, defaultVariantColorsResolver, type CSSVariablesResolver, type MantineColorsTuple } from "@mantine/core";

// Jam magenta (#B5306A) as a Mantine palette, index 6 = the accent. The app's
// primary color reads the chosen accent's tokens instead (cssVariables); the
// VS Code webview, which keeps Jam magenta, reads this palette.
const jam: MantineColorsTuple = ["#F9EEF3", "#F0D6E1", "#E5B7CB", "#DA98B4", "#CD729A", "#C04F80", "#B5306A", "#9F2A5D", "#8A2451", "#741F44"];

export const theme = createTheme({
  primaryColor: "jam",
  colors: { jam },
  fontFamily: '"IBM Plex Sans", ui-sans-serif, system-ui, sans-serif',
  fontFamilyMonospace: '"IBM Plex Mono", ui-monospace, Menlo, monospace',
  fontSizes: { xs: "12px", sm: "13px", md: "14px", lg: "16px", xl: "18px" },
  defaultRadius: "md",
  // A filled primary component's text is --on-accent, not always white: Ink's
  // dark accent is light.
  variantColorResolver: (input) => {
    const colors = defaultVariantColorsResolver(input);
    const primary = input.color === undefined || input.color === "jam";
    return primary && input.variant === "filled" ? { ...colors, color: "var(--on-accent)" } : colors;
  },
});

// Mantine's variables as the tokens of src/look/tokens.css, which resolve the
// scheme themselves, so both schemes take the same values.
const tokens: Record<string, string> = {
  "--mantine-color-body": "var(--bg)",
  "--mantine-color-text": "var(--text)",
  "--mantine-color-bright": "var(--text)",
  "--mantine-color-dimmed": "var(--dim)",
  "--mantine-color-placeholder": "var(--dim)",
  "--mantine-color-anchor": "var(--link)",
  "--mantine-color-default": "var(--control)",
  "--mantine-color-default-hover": "var(--control-hover)",
  "--mantine-color-default-color": "var(--text)",
  "--mantine-color-default-border": "var(--line)",
  "--mantine-primary-color-contrast": "var(--on-accent)",
  "--mantine-color-jam-text": "var(--accent-text)",
  "--mantine-color-jam-filled": "var(--accent)",
  "--mantine-color-jam-filled-hover": "color-mix(in srgb, var(--accent) 85%, var(--on-accent))",
  "--mantine-color-jam-light": "var(--accent-soft)",
  "--mantine-color-jam-light-hover": "color-mix(in srgb, var(--accent) 8%, var(--accent-soft))",
  "--mantine-color-jam-light-color": "var(--accent-text)",
  "--mantine-color-jam-outline": "var(--accent-text)",
  "--mantine-color-jam-outline-hover": "var(--accent-soft)",
};

// cssVariables is the MantineProvider's cssVariablesResolver for the user
// area, the admin console, and the manual.
export const cssVariables: CSSVariablesResolver = () => ({ variables: {}, light: tokens, dark: tokens });
