import { Button, Group, Loader, Text } from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { useState, type ReactNode } from "react";
import { RecipientPicker } from "../compose/RecipientPicker";
import { NewSession } from "../compose/NewSession";
import { useBoot } from "../BootContext";
import { useChimes } from "../sounds/chimes";
import { NavLink as RouterLink, useLocation, useParams } from "react-router";
import { useRail } from "./useRail";
import { RailSections, withoutWork } from "./RailSections";
import { LookupBox, LookupResults } from "./Lookup";
import { useAppBadge } from "../push/useAppBadge";
import { Problem } from "../Problem";
import { conversationPath, sessionPath } from "../paths";
import { useScope } from "../scope/useScope";
import { scoped } from "../scope/scope";
import { allOutOfScope, NothingInScope } from "../scope/NothingInScope";
import { hasSession, linkProps, type RailOpen } from "./open";

// Rail is the Jam app's rail in Comms: without work logs, which the Work tab
// shows (the architecture book's The member tabs, pl5s). On its own it
// marks the route's conversation or session and its rows link there; as the
// dock's rail panel, open opens them in panels, and active and activeSession
// mark the dock's. In the stage's flyout (dock/Flyout.tsx), open peeks and
// its twice opens a tab. quiet leaves the app badge and the chimes to
// RailSignals, where the rail comes and goes (a narrow screen's drawer).
export function Rail({ open, active, activeSession, quiet = false }: { open?: RailOpen; active?: string; activeSession?: string; quiet?: boolean } = {}) {
  const params = useParams();
  const channel = open ? active : params.channel;
  const session = open ? activeSession : params.session;
  const { data, error, isPending, dataUpdatedAt } = useRail(channel);
  const { data: scope, isLoading: scopeLoading } = useScope();
  useAppBadge(quiet ? undefined : data?.unreadTotal);
  const here = useLocation();
  const [picking, picker] = useDisclosure(false);
  const [starting, starter] = useDisclosure(false);
  const boot = useBoot();
  const [q, setQ] = useState("");
  useChimes(quiet ? undefined : data, dataUpdatedAt, channel);
  // The lookup box and the New message (and New session) buttons head every
  // state of the rail, so a member with no conversations yet can start one.
  // While the box has text, its results take the sections' place.
  const frame = (body: ReactNode) => (
    <>
      <LookupBox q={q} onChange={setQ} />
      <Group gap="xs" m="xs">
        <Button size="xs" variant="light" onClick={picker.open}>New message</Button>
        {boot.newSession && <Button size="xs" variant="light" onClick={starter.open}>New session</Button>}
      </Group>
      <RecipientPicker opened={picking} onClose={picker.close} />
      {boot.newSession && <NewSession opened={starting} onClose={starter.close} />}
      {q.trim() ? <LookupResults q={q} active={channel} activeSession={session} open={open} /> : body}
    </>
  );
  // The rows wait for the scope too, so rows out of it don't flash first.
  if (isPending || scopeLoading) return frame(<Loader m="md" size="sm" />);
  if (error) return frame(<Problem error={error} here={here.pathname + here.search} />);
  const rail = withoutWork(data);
  if (rail.me.length + rail.agents.length + rail.history.length === 0) {
    return frame(<Text c="dimmed" size="sm" m="md">No conversations yet. Start one with New message.</Text>);
  }
  // The scope filters the rows client-side; the History isn't filtered.
  if (allOutOfScope(rail, scoped(rail, scope))) return frame(<NothingInScope />);
  return frame(
    <RailSections withWork={false} rail={data} scope={scope} active={channel} activeSession={session}
      rowProps={(r) => linkProps(RouterLink, conversationPath(r.id, r.short_id), open && (() => open.conversation(r.id, hasSession(r))),
        open?.twice && (() => open.twice?.conversation(r.id, hasSession(r))))}
      cardProps={(a) => linkProps(RouterLink, sessionPath(a.session, a.short_session), open && (() => open.session(a.session)),
        open?.twice && (() => open.twice?.session(a.session)))} />,
  );
}
