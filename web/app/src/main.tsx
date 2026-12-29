import "@mantine/core/styles.css";
import "@mantine/notifications/styles.css";
import "@fontsource/ibm-plex-sans/400.css";
import "@fontsource/ibm-plex-sans/600.css";
import "@fontsource/ibm-plex-mono/400.css";

// One bundle, three areas: each is its own lazily loaded chunk, so no
// area's initial load carries another's.
const root = document.getElementById("root")!;
if (location.pathname.startsWith("/app/admin/")) {
  void import("./admin/start").then((m) => m.start(root));
} else if (location.pathname.startsWith("/app/manual/")) {
  void import("./manual/start").then((m) => m.start(root));
} else {
  void import("./start").then((m) => m.start(root));
}
