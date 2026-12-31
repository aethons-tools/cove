import { Loader, Text } from "@mantine/core";
import { useEffect } from "react";
import { useLocation, useNavigate, useSearchParams } from "react-router";
import { useBoot } from "../BootContext";
import { APP, statusPath } from "../paths";
import { statusProject } from "../scope/scope";
import { useScope } from "../scope/useScope";

// Home is /app/user/. It turns the old Inbox's links (?c=<channel>
// [&board=<id>][&tab=<tab>], from bookmarks, notifications and /me/?c=
// redirects) into the app's routes. Else, where it's drawn (a narrow
// screen), it shows the map the stage would have forward: the first of the
// member's projects in scope, else their first (the architecture book's
// stage page, Narrow screens); with no project, it points at ☰.
export function Home() {
  const [q] = useSearchParams();
  const { hash } = useLocation();
  const go = useNavigate();
  const boot = useBoot();
  const { data: scope, isPending } = useScope();
  const c = q.get("c"), board = q.get("board"), tab = q.get("tab");
  const map = isPending ? "" : statusProject(boot.projects, scope);
  useEffect(() => {
    if (board) void go(`${APP}boards/${encodeURIComponent(board)}`, { replace: true });
    else if (c) void go(`${APP}c/${encodeURIComponent(c)}${tab ? `?tab=${encodeURIComponent(tab)}` : ""}${hash}`, { replace: true });
    else if (map) void go(statusPath(map), { replace: true });
  }, [board, c, tab, hash, map, go]);
  if (board || c || map) return null;
  if (isPending) return <Loader m="md" size="sm" />;
  return <Text c="dimmed">Open a conversation, a book, or a work item from ☰.</Text>;
}
