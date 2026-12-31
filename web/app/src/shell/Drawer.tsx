import { Drawer, Loader } from "@mantine/core";
import { lazy, Suspense } from "react";
import type { FlyoutList } from "../dock/Flyout";

// The drawer's lists are the flyout's (dock/Flyout.tsx): a chunk of their
// own, loaded when the drawer first opens, out of the narrow screen's first
// load.
const Lists = lazy(() => import("./DrawerLists"));

// NavDrawer is a narrow screen's flyout (the architecture book's stage page,
// Narrow screens): ☰ in the title bar opens it over the page, at the list
// it showed last. A single click on a row, a card, or a book opens the
// thing's route, as a double-click does, and closes the drawer.
export function NavDrawer({ opened, onClose, list, setList }: {
  opened: boolean; onClose: () => void; list: FlyoutList; setList: (l: FlyoutList) => void;
}) {
  return (
    <Drawer.Root opened={opened} onClose={onClose} size="min(360px, 90vw)" styles={{
      content: { display: "flex", flexDirection: "column" },
      body: { flex: 1, minHeight: 0, display: "flex", flexDirection: "column", padding: 0 },
    }}>
      <Drawer.Overlay />
      <Drawer.Content aria-label="Lists">
        <Drawer.Body>
          <Suspense fallback={<Loader m="md" size="sm" />}>
            <Lists list={list} setList={setList} onOpened={onClose} />
          </Suspense>
        </Drawer.Body>
      </Drawer.Content>
    </Drawer.Root>
  );
}
