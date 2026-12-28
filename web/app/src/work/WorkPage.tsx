import { Loader } from "@mantine/core";
import { lazy, Suspense } from "react";

// The pane loads with the page, out of the app's first load.
const WorkItemPane = lazy(() => import("../panes/WorkItemPane").then((m) => ({ default: m.WorkItemPane })));

// WorkPage is a unit of work's page (/app/user/w/<key>, manual
// concepts/work.md#seeing-the-work): the work item pane, filling the page,
// until the Work tab shows it (member-tabs.md).
export function WorkPage({ unitKey }: { unitKey: string }) {
  return (
    <div style={{ height: "calc(100dvh - var(--app-shell-header-height, 0px) - 2 * var(--app-shell-padding, 0px))" }}>
      <Suspense fallback={<Loader m="md" size="sm" />}>
        <WorkItemPane unitKey={unitKey} mode="pane" />
      </Suspense>
    </div>
  );
}
