import { AppShell, Loader } from "@mantine/core";
import { useMediaQuery } from "@mantine/hooks";
import { lazy, Suspense } from "react";
import { Outlet, useLocation } from "react-router";
import type { Bootstrap } from "../api/types";
import { currentTab, UserTitleBar } from "./TitleBar";
import { Rail } from "../rail/Rail";
import { useLiveEvents } from "../live/useLiveEvents";
import { BootContext } from "../BootContext";
import { NARROW } from "../session/layout";

// The dock and its panels load with the first wide screen, which keeps them
// out of the initial load.
const WideShell = lazy(() => import("./WideShell"));

// WIDE is a screen the dock is drawn on: one NARROW doesn't match.
export const WIDE = `not all and ${NARROW}`;

// Shell is the user area's frame: the title bar over the open tab. On a wide
// screen the tabs are views of one dock, the rail one of its panels
// (member-tabs.md, The dock: WideShell); in a narrower window, the rail is
// Comms' own (The tabs): Map, Books, and Work fill the page.
export function Shell({ boot }: { boot: Bootstrap }) {
  useLiveEvents();
  // Read at once, so a wide screen never draws the narrow pages first.
  const wide = useMediaQuery(WIDE, false, { getInitialValueInEffect: false });
  return (
    <BootContext value={boot}>
      {wide ? <Suspense fallback={<Loader m="md" size="sm" />}><WideShell boot={boot} /></Suspense> : <NarrowShell boot={boot} />}
    </BootContext>
  );
}

function NarrowShell({ boot }: { boot: Bootstrap }) {
  const comms = currentTab(useLocation().pathname) === "comms";
  return (
    <AppShell header={{ height: 48 }} navbar={comms ? { width: 300, breakpoint: "sm" } : undefined} padding="md">
      <AppShell.Header><UserTitleBar boot={boot} /></AppShell.Header>
      {comms && <AppShell.Navbar><Rail /></AppShell.Navbar>}
      <AppShell.Main><Outlet /></AppShell.Main>
    </AppShell>
  );
}
