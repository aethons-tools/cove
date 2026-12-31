import { useEffect, useMemo, useState } from "react";
import { useSearchParams } from "react-router";
import type { ApiError } from "../api/client";
import type { StatusView } from "../api/types";
import { DrillWindow } from "./DrillWindow";
import { createMapStore, fromSearch } from "./mapState";
import { BlockerCard, TicketCard } from "./TicketCard";
import { Chats, Lists, Loaded, Stage, TopBar, useView, type Windows } from "./view";
import "../panes/look.css";
import "./status.css";

// StatusPage is a project's status view (metafore/books/architecture/usage/jam/status-view.md)
// as a page, as a narrow window shows it: the top bar with a meter per
// status and Books, the status lists on the left, the map with a marker per
// ticket in the middle, and the standing agents' chats on the right.
// Clicking a district or a marker opens its window and points the chats at
// it. The Map | Board switch shows the map or the project's Books view,
// where what the viewer points at points the chats. Each keeps its own
// target, and once shown stays mounted while hidden, so the map keeps its
// zoom and windows and the Books view its page and scroll. On a wide screen
// the stage's map tab shows the same parts (parts.tsx).
export function StatusPage({ project }: { project: string }) {
  return <Loaded project={project}>{(v, stale) => <Page v={v} stale={stale} />}</Loaded>;
}

function Page({ v, stale }: { v: StatusView; stale: ApiError | null }) {
  // ?district= opens a district's window, and ?ticket= a ticket's card.
  const [search] = useSearchParams();
  const [store] = useState(() => createMapStore(fromSearch(search)));
  const windows = useMemo<Windows>(() => ({
    card: (card) => store.set({ card }),
    district: () => {},
    closeDistricts: () => {},
  }), [store]);
  const x = useView(v, store, windows);
  const { s, tickets, districts, nameOf } = x;
  const openT = s.card?.kind === "ticket" ? tickets.find((t) => t.identifier === s.card!.id) : undefined;
  const openB = s.card?.kind === "blocker" ? v.outside.find((b) => b.identifier === s.card!.id) : undefined;
  // The window shows the live district, by identifier, as the card does.
  const drill = s.drillId ? districts.find((d) => d.id === s.drillId) : undefined;
  // A refresh that drops the card's ticket closes the card for good.
  const lost = !!s.card && !openT && !openB;
  useEffect(() => { if (lost) store.set({ card: null }); }, [lost, store]);
  const close = () => store.set({ card: null });

  return (
    <div className="status-view jam-look">
      <TopBar x={x} />
      <div className={s.onBoard ? "main on-board" : "main"}>
        <Lists x={x} hidden={s.onBoard} />
        <Stage x={x} stale={stale} />
        <Chats x={x} />
      </div>
      <div hidden={s.onBoard}>
        {drill && <DrillWindow key={drill.id} d={drill} tickets={tickets} onTicket={x.openTicket} onClose={x.ground} />}
        {openT && <TicketCard key={openT.identifier} t={openT} district={nameOf(openT.district)} onAsk={x.ask} onClose={close} />}
        {openB && (
          <BlockerCard key={openB.identifier} b={openB} district={nameOf(openB.district)}
            blocks={tickets.filter((t) => t.blockers.some((b) => b.identifier === openB.identifier))} onTicket={x.openTicket} onClose={close} />
        )}
      </div>
    </div>
  );
}
