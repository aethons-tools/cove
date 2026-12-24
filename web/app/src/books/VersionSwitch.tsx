import { Group, NativeSelect, SegmentedControl, Text } from "@mantine/core";
import { GOAL, NEXT } from "./where";

// Left is a request the version leaves out, and why (render/apply.ts).
type Left = { req: string; reason: "errors" | "conflict" | "not-after" | "after" | "cycle" | "unknown" };

const WHY: Record<Left["reason"], string> = {
  errors: "it has errors", conflict: "it conflicts", "not-after": "it isn't after a request it overlaps",
  after: "a request in its after is left out", cycle: "its after goes round", unknown: "no such request",
};

// VersionSwitch picks the version shown: Next (as-is), Goal (every open
// request applied and marked), or a request (it and those in its after). It
// says which requests the version leaves out, and why. It is off while the
// request shown is edited.
export function VersionSwitch({ version, requests, left = [], onVersion, disabled }: {
  version: string;
  requests: { id: string; title: string }[];
  left?: Left[];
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
      {left.length > 0 && (
        <Text size="xs" c="dimmed" role="note">
          Left out: {left.map((l) => `${l.req} (${WHY[l.reason]})`).join(", ")}
        </Text>
      )}
    </Group>
  );
}
