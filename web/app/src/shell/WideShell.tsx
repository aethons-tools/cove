import { AppShell } from "@mantine/core";
import { useState } from "react";
import { Outlet, useLocation } from "react-router";
import type { Bootstrap } from "../api/types";
import { UserTitleBar } from "./TitleBar";
import { Stage, StageProvider, useStage } from "../dock/Stage";
import { Flyout } from "../dock/Flyout";
import { DockRoute, tabAt, useBoardChannel } from "../dock/DockRoute";
import { useMapHome } from "../status/parts";
import { RailSignals } from "../rail/signals";

// WideShell is the user area's frame on a wide screen (the architecture
// book's stage page, The stage): the title bar, with no member tabs, over
// the flyout's strip and the stage. A route the stage doesn't hold (new, an
// unknown path, an old Inbox link, a board that isn't the person's) draws
// its page instead, while the stage waits hidden.
export default function WideShell({ boot }: { boot: Bootstrap }) {
  const home = useMapHome();
  return <StageProvider home={home}><Frame boot={boot} home={home} /></StageProvider>;
}

function Frame({ boot, home }: { boot: Bootstrap; home?: string }) {
  const { resetLayout } = useStage();
  const { pathname, search, hash } = useLocation();
  const ref = tabAt({ pathname, search, hash });
  const board = useBoardChannel(ref?.board);
  const staged = !!ref && !board.failed;
  // Reset layout lays out the default, then the address's thing opens
  // again (epoch).
  const [epoch, setEpoch] = useState(0);
  const reset = () => {
    resetLayout();
    setEpoch((e) => e + 1);
  };
  return (
    <AppShell header={{ height: 48 }} padding={staged ? 0 : "md"}>
      <AppShell.Header><UserTitleBar boot={boot} stage={{ reset }} /></AppShell.Header>
      <AppShell.Main>
        <DockRoute home={home} epoch={epoch} />
        {/* The badge and the chimes, flyout open or closed; the address is
            the active tab's, whose conversation doesn't chime. */}
        <RailSignals open={ref?.kind === "conversation" ? ref.param ?? board.channel ?? null : null} />
        <div className="jam-dock-main jam-stage-main" hidden={!staged}>
          <Flyout />
          <div className="jam-stage-box"><Stage /></div>
        </div>
        {!staged && <Outlet />}
      </AppShell.Main>
    </AppShell>
  );
}
