import { AppShell } from "@mantine/core";
import { Outlet, useLocation, useNavigate } from "react-router";
import type { Bootstrap } from "../api/types";
import { UserTitleBar, type DockBar } from "./TitleBar";
import { Dock, DockProvider, useDock } from "../dock/Dock";
import { DockRoute, openAt, panelsAt, routeOf, tabOf, tabPanel } from "../dock/DockRoute";

// WideShell is the user area's frame on a wide screen (member-tabs.md, The
// dock): the title bar over the dock, with no navbar, the rail being one of
// the dock's panels. A route the dock doesn't hold (new, boards/…, an
// unknown path, an old Inbox link) draws its page instead, while the dock
// waits hidden.
export default function WideShell({ boot }: { boot: Bootstrap }) {
  return <DockProvider><Frame boot={boot} /></DockProvider>;
}

function Frame({ boot }: { boot: Bootstrap }) {
  const { api, follow, open, resetLayout } = useDock();
  const { pathname, search } = useLocation();
  const navigate = useNavigate();
  const docked = panelsAt({ pathname, search }).length > 0;
  const bar: DockBar | undefined = api ? {
    current: docked ? tabOf(follow.recent[0]) : undefined,
    bring: (tab) => {
      const id = tabPanel(api, follow, tab);
      if (!id) return false;
      api.getPanel(id)?.api.setActive();
      // Under another page, the dock shows again at the panel's route.
      const to = docked ? null : routeOf(api, follow, id);
      if (to) void navigate(to);
      return true;
    },
    reset: () => {
      resetLayout();
      openAt(open, { pathname, search });
    },
  } : undefined;
  return (
    <AppShell header={{ height: 48 }} padding={docked ? 0 : "md"}>
      <AppShell.Header><UserTitleBar boot={boot} dock={bar} /></AppShell.Header>
      <AppShell.Main>
        <DockRoute />
        <div className="jam-dock-main" hidden={!docked}><Dock /></div>
        {!docked && <Outlet />}
      </AppShell.Main>
    </AppShell>
  );
}
