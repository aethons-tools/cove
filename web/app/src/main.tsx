import "@mantine/core/styles.css";
import "@mantine/notifications/styles.css";
import "@fontsource/ibm-plex-sans/400.css";
import "@fontsource/ibm-plex-sans/600.css";
import "@fontsource/ibm-plex-mono/400.css";

// One bundle, three areas: each is its own lazily loaded chunk, so no
// area's initial load carries another's.
const root = document.getElementById("root")!;
// failed says so when an area's chunk doesn't load (offline, or a deploy
// replaced it): without its chunk there's no Mantine to show a Problem with.
const failed = (e: unknown) => {
  console.error(e);
  root.textContent = "Jam couldn't load. Reload the page to try again.";
};
if (location.pathname.startsWith("/app/admin/")) {
  void import("./admin/start").then((m) => m.start(root), failed);
} else if (location.pathname.startsWith("/app/manual/")) {
  void import("./manual/start").then((m) => m.start(root), failed);
} else {
  void import("./start").then((m) => m.start(root), failed);
}
