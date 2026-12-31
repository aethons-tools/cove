import { AppShell, Loader } from "@mantine/core";
import { useMediaQuery } from "@mantine/hooks";
import { lazy, Suspense, useCallback, useState } from "react";
import { Outlet, useLocation } from "react-router";
import type { Bootstrap } from "../api/types";
import type { FlyoutList } from "../dock/Flyout";
import { UserTitleBar } from "./TitleBar";
import { NavDrawer } from "./Drawer";
import { RailSignals } from "../rail/signals";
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
// (member-tabs.md, The dock: WideShell); in a narrower window, the route's
// page fills the main, and ☰ opens the flyout's lists as a drawer (the
// architecture book's stage page, Narrow screens).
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

// NarrowShell is the title bar over the route's page, with the drawer,
// which keeps the list it showed last, and closes when the page changes
// (what a list opens, a new conversation the drawer's New message lands in).
// RailSignals keeps the app badge and the chimes going while the drawer,
// and the rail in it, is closed.
function NarrowShell({ boot }: { boot: Bootstrap }) {
  const { pathname } = useLocation();
  const [opened, setOpened] = useState(false);
  const [list, setList] = useState<FlyoutList>("conversations");
  const [at, setAt] = useState(pathname);
  if (at !== pathname) {
    setAt(pathname);
    setOpened(false);
  }
  const close = useCallback(() => setOpened(false), []);
  return (
    <AppShell header={{ height: 48 }} padding="md">
      <AppShell.Header><UserTitleBar boot={boot} drawer={{ opened, toggle: () => setOpened((o) => !o) }} /></AppShell.Header>
      <RailSignals />
      <NavDrawer opened={opened} onClose={close} list={list} setList={setList} />
      <AppShell.Main><Outlet /></AppShell.Main>
    </AppShell>
  );
}
