import { useParams } from "react-router";
import { useAppBadge } from "../push/useAppBadge";
import { useChimes } from "../sounds/chimes";
import { useRail } from "./useRail";

// RailSignals keeps the app badge and the chimes going where no Rail is
// always drawn (a narrow screen, whose rail is in the drawer): the rail of
// the route's conversation, as the title bar reads it.
export function RailSignals(): null {
  const { channel } = useParams();
  const { data, dataUpdatedAt } = useRail(channel);
  useAppBadge(data?.unreadTotal);
  useChimes(data, dataUpdatedAt, channel);
  return null;
}

