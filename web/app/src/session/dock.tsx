import { Loader } from "@mantine/core";
import { lazy, Suspense } from "react";
import type { PanelProps } from "../dock/panels";

// The session view's panels in the dock (the architecture book's
// member-tabs.md, Panels). Each loads DockPanels.tsx when first drawn: it
// imports Dock.tsx, which imports panels.tsx, which imports this module,
// so a static import would be a cycle.
type Name = "SessionPanel" | "ThinkingPanel" | "PreviewsPanel" | "ArtifactsPanel" | "StatusPanel";

const load = (name: Name) => {
  const Lazy = lazy(() => import("./DockPanels").then((m) => ({ default: m[name] })));
  const Panel = (p: PanelProps) => <Suspense fallback={<Loader size="sm" m="sm" />}><Lazy {...p} /></Suspense>;
  Panel.displayName = name;
  return Panel;
};

export const SessionPanel = load("SessionPanel");
export const ThinkingPanel = load("ThinkingPanel");
export const PreviewsPanel = load("PreviewsPanel");
export const ArtifactsPanel = load("ArtifactsPanel");
export const StatusPanel = load("StatusPanel");
