import { Loader } from "@mantine/core";
import { lazy, Suspense, type ComponentType } from "react";
import type { PanelProps } from "../dock/panels";

// The Books view's panels in the dock (the architecture book's
// member-tabs.md, Panels): books, a project's Books view, and page-details,
// the page details of the books panel that was active last. The narrow
// layout's BooksPage draws the same view, with the details under the page.
// They load with their first use (DockPanels.tsx), which keeps the Books
// view out of the dock's chunk, and the dock's kinds (panels.tsx) free of
// the dock that draws them.
const panel = (name: "BooksPanel" | "PageDetailsPanel"): ComponentType<PanelProps> => {
  const P = lazy(() => import("./DockPanels").then((m): { default: ComponentType<PanelProps> } => ({ default: m[name] })));
  return function DockPanel(props: PanelProps) {
    return <Suspense fallback={<Loader m="md" size="sm" />}><P {...props} /></Suspense>;
  };
};

export const BooksPanel = panel("BooksPanel");
export const PageDetailsPanel = panel("PageDetailsPanel");
