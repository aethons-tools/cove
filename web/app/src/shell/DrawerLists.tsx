import { Tabs } from "@mantine/core";
import { useMemo } from "react";
import { useNavigate } from "react-router";
import { FlyoutLists, LISTS, useListDots, type FlyoutList, type Opener } from "../dock/Flyout";
import type { TabKind } from "../dock/kinds";
import { booksPath, conversationPath, sessionPath, statusPath, workPath } from "../paths";
import type { MouseEvent } from "react";
import { useTreeProjects } from "../work/tree/WorkTab";

// routeOf is the route of kind's param, as the stage's tab kinds have it
// (dock/kinds.tsx, which brings every area's parts with it).
const routeOf: Record<TabKind, (param: string) => string> = {
  map: statusPath,
  conversation: (p) => conversationPath(p),
  session: (p) => sessionPath(p),
  book: (p) => { const i = p.indexOf("/"); return i < 0 ? booksPath(p) : booksPath(p.slice(0, i), p.slice(i + 1) || undefined); },
  work: workPath,
};

// DrawerLists are the drawer's three lists, as tabs, each with its icon
// and its needs-you dot. Whatever a list opens, it opens at its route, and
// onOpened closes the drawer; the conversations' rows follow their own
// links (FlyoutLists' follow), and a plain click on a link closes it too,
// one to the page already open included.
export default function DrawerLists({ list, setList, onOpened }: {
  list: FlyoutList; setList: (l: FlyoutList) => void; onOpened: () => void;
}) {
  const navigate = useNavigate();
  const projects = useTreeProjects();
  const dots = useListDots(projects);
  const opener = useMemo<Opener>(() => {
    const go = (kind: TabKind, param: string) => {
      void navigate(routeOf[kind](param));
      onOpened();
    };
    return { peek: go, tab: go, once: true };
  }, [navigate, onOpened]);
  return (
    <Tabs value={list} onChange={(v) => v && setList(v as FlyoutList)} keepMounted={false}
      style={{ flex: 1, minHeight: 0, display: "flex", flexDirection: "column" }}>
      <Tabs.List grow>
        {LISTS.map(({ list: l, label, icon: Icon }) => (
          <Tabs.Tab key={l} value={l} leftSection={<Icon />}
            rightSection={dots[l] ? <span className="rail-needs" role="img" title="Needs you" aria-label="Needs you">●</span> : undefined}>
            {label}
          </Tabs.Tab>
        ))}
      </Tabs.List>
      <Tabs.Panel value={list} style={{ flex: 1, minHeight: 0, overflowY: "auto", display: "flex", flexDirection: "column" }} onClick={(e: MouseEvent) => {
        if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return; // a new tab: the drawer stays
        if (e.target instanceof Element && e.target.closest("a[href]")) onOpened();
      }}>
        <FlyoutLists list={list} projects={projects} opener={opener} follow />
      </Tabs.Panel>
    </Tabs>
  );
}
