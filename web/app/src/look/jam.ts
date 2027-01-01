import type { MantineColorsTuple } from "@mantine/core";

// jam is Jam magenta (#B5306A) as a Mantine palette, index 6 = the accent:
// Mantine's primary palette, which needs real colors to compute its shades.
// The app's theme (src/theme.ts) names it but reads the tokens instead; the
// VS Code webview, which keeps Jam magenta, reads it. tokens.test.ts lets it
// hold hex, as it does tokens.css.
export const jam: MantineColorsTuple = ["#F9EEF3", "#F0D6E1", "#E5B7CB", "#DA98B4", "#CD729A", "#C04F80", "#B5306A", "#9F2A5D", "#8A2451", "#741F44"];
