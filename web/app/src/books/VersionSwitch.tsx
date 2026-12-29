import { SegmentedControl } from "@mantine/core";
import { GOAL, NEXT } from "./where";

// VersionSwitch picks the version shown: Next (as-is) or Goal (every open
// request applied and marked). A request's version, from ?v= or the Work
// tab's books pane, has no picker here: it shows with neither selected. It is
// off while the request shown is edited.
export function VersionSwitch({ version, onVersion, disabled }: {
  version: string;
  onVersion: (v: string) => void;
  disabled?: boolean;
}) {
  const plain = version === NEXT || version === GOAL;
  return (
    <SegmentedControl size="xs" aria-label="Version" className="book-version" disabled={disabled} value={plain ? version : ""} onChange={onVersion}
      data={[{ value: NEXT, label: "Next" }, { value: GOAL, label: "Goal" }]} />
  );
}
