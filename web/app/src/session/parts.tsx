import type { PartProps } from "../dock/kinds";

// The session's parts of a stage tab (the architecture book's stage page, Tab
// kinds): placeholders, each filled in by its own change.

export function ActivityPart({ param }: PartProps) {
  return <div className="dock-stub">Activity · {param}</div>;
}

export function ThinkingPart({ param }: PartProps) {
  return <div className="dock-stub">Thinking · {param}</div>;
}

export function PreviewsPart({ param }: PartProps) {
  return <div className="dock-stub">Previews · {param}</div>;
}

export function ArtifactsPart({ param }: PartProps) {
  return <div className="dock-stub">Artifacts · {param}</div>;
}
