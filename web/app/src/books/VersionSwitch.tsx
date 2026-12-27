import { Group, NativeSelect, SegmentedControl } from "@mantine/core";
import { GOAL, NEXT } from "./where";

// VersionSwitch picks the version shown: Next (as-is), Goal (every open
// request applied and marked), or a request (it and those in its after). It is off while the
// request shown is edited.
export function VersionSwitch({ version, requests, onVersion, disabled }: {
  version: string;
  requests: { id: string; title: string }[];
  onVersion: (v: string) => void;
  disabled?: boolean;
}) {
  const request = version !== NEXT && version !== GOAL ? version : "";
  return (
    <Group gap="sm" className="book-version">
      <SegmentedControl size="xs" aria-label="Version" disabled={disabled} value={request ? "" : version} onChange={onVersion}
        data={[{ value: NEXT, label: "Next" }, { value: GOAL, label: "Goal" }]} />
      {requests.length > 0 && (
        <NativeSelect size="xs" aria-label="Spec" disabled={disabled} value={request} onChange={(e) => onVersion(e.currentTarget.value || NEXT)}
          data={[{ value: "", label: "A spec…" }, ...requests.map((r) => ({ value: r.id, label: r.title ? `${r.id}: ${r.title}` : r.id }))]} />
      )}
    </Group>
  );
}
