import { AppShell } from "@mantine/core";
import { Outlet, useLocation } from "react-router";
import type { Bootstrap } from "../api/types";
import { currentTab, UserTitleBar } from "./TitleBar";
import { Rail } from "../rail/Rail";
import { useLiveEvents } from "../live/useLiveEvents";
import { BootContext } from "../BootContext";

// Shell is the user area's frame: the title bar over the open tab. The rail
// is Comms' own (member-tabs.md, The tabs): Map, Books, and Work fill the
// page.
export function Shell({ boot }: { boot: Bootstrap }) {
  useLiveEvents();
  const comms = currentTab(useLocation().pathname) === "comms";
  return (
    <BootContext value={boot}>
      <AppShell header={{ height: 48 }} navbar={comms ? { width: 300, breakpoint: "sm" } : undefined} padding="md">
        <AppShell.Header><UserTitleBar boot={boot} /></AppShell.Header>
        {comms && <AppShell.Navbar><Rail /></AppShell.Navbar>}
        <AppShell.Main><Outlet /></AppShell.Main>
      </AppShell>
    </BootContext>
  );
}
