import type { MantineColorsTuple } from "@mantine/core";

// jam is Jam magenta (#B5306A) as a Mantine palette, index 6 = the accent:
// the primary color of the VS Code webview, which keeps VS Code's colors and
// Jam magenta. It lives here, with the webview, because the look's hex
// colors live only in src/look/tokens.css and src/vscode/; the app's theme
// (src/theme.ts) names it as its primary palette but reads the tokens.
export const jam: MantineColorsTuple = ["#F9EEF3", "#F0D6E1", "#E5B7CB", "#DA98B4", "#CD729A", "#C04F80", "#B5306A", "#9F2A5D", "#8A2451", "#741F44"];
