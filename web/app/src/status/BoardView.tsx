import { Loader } from "@mantine/core";
import { lazy, Suspense, useCallback, useMemo, useState } from "react";
import { useNavigate } from "react-router";
import type { Point } from "../books/point";
import { NEXT, whereOf, type Where } from "../books/where";
import { statusPath } from "../paths";

// The Books view is a chunk of its own, loaded when the Board first shows.
const BooksPage = lazy(() => import("../books/BooksPage"));

// BoardView is the status view's Board: the project's Books view, with its
// editor, in the map's place (status-page.md, "Board"). It keeps where the
// Books view is itself, so the status page's route stays; a link to the
// status page opens the map at its district or ticket (onStatus), and any
// other link leaves for its route. onPoint hears what the viewer points at.
export function BoardView({ project, onPoint, onStatus }: {
  project: string;
  onPoint: (p: Point) => void;
  onStatus: (search: URLSearchParams) => void;
}) {
  const navigate = useNavigate();
  const [where, setWhere] = useState<Where>({ path: "", version: NEXT, hash: "" });
  const go = useCallback((to: string) => {
    const w = whereOf(project, to);
    if (w) return setWhere(w);
    const url = new URL(to, "http://app.invalid");
    if (url.pathname === statusPath(project)) return onStatus(url.searchParams);
    void navigate(to);
  }, [project, onStatus, navigate]);
  const embed = useMemo(() => ({ where, go, onPoint }), [where, go, onPoint]);
  return (
    <div className="board">
      <Suspense fallback={<Loader m="md" size="sm" />}>
        <BooksPage embed={embed} />
      </Suspense>
    </div>
  );
}
