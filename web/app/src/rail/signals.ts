import { useParams } from "react-router";
import { useAppBadge } from "../push/useAppBadge";
import { useChimes } from "../sounds/chimes";
import { useRail } from "./useRail";

// RailSignals keeps the app badge and the chimes going where no Rail is
// always drawn (a narrow screen's rail is in the drawer, a wide screen's in
// the flyout): the rail of open, the conversation on screen, which doesn't
// chime; left out, the route's, as the title bar reads it. Each shell draws
// one.
export function RailSignals({ open }: { open?: string | null }): null {
  const params = useParams();
  const channel = open === undefined ? params.channel : open ?? undefined;
  const { data, dataUpdatedAt } = useRail(channel);
  useAppBadge(data?.unreadTotal);
  useChimes(data, dataUpdatedAt, channel);
  return null;
}

