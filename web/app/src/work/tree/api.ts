import { notifications } from "@mantine/notifications";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiGet, apiPut, POLL_MS, type ApiError } from "../../api/client";
import type { WorkTree, WorkTreePrefs } from "../../api/types";
import { APP } from "../../paths";
import { isGrouping, isSorting, type Grouping, type Sorting } from "./model";

// workTabPath is the stage's work tab, with the unit key open (the
// architecture book's stage page, "The address"); search, such as
// ?books=all, is kept as given.
export const workTabPath = (key = "", search = "") =>
  `${APP}work` + (key ? `/${encodeURIComponent(key)}` : "") + search;

// useWorkTree is GET api/work: the units of projects (the scope's member
// projects), with Done and Canceled when closed. Its key is the title bar's
// (useWorkNeedsYou), so the two share the open tree, and under "work", so
// the events stream's changed signal refetches it (useLiveEvents); a new
// key keeps the rows it had until its own arrive.
export function useWorkTree(projects: string[], closed: boolean, enabled = true) {
  const q = new URLSearchParams(projects.map((p) => ["project", p]));
  if (closed) q.set("closed", "1");
  return useQuery<WorkTree, ApiError>({
    queryKey: ["work", "tree", q.toString()],
    queryFn: () => apiGet<WorkTree>(`work?${q}`),
    refetchInterval: POLL_MS,
    placeholderData: keepPreviousData,
    enabled,
  });
}

// useWorkNeedsYou is whether a row of the work tree of projects needs the
// viewer: the stage's Work dot (the architecture book's stage page, The
// flyout). It shares the open tree's key; none ask for no tree, and none
// need the viewer (the tree's last rows, which it keeps, don't count).
export function useWorkNeedsYou(projects: string[]): boolean {
  const { data } = useWorkTree(projects, false, projects.length > 0);
  return projects.length > 0 && !!data?.units.some((u) => u.needsYou);
}

export type TreePrefs = { group: Grouping; sort: Sorting };

// DEFAULT_PREFS are a user's with none saved: by state, by priority.
export const DEFAULT_PREFS: TreePrefs = { group: "state", sort: "priority" };

const PREFS = ["prefs", "work-tree"];

// useTreePrefs is the viewer's saved grouping and sorting
// (GET api/prefs/work-tree); until it answers, or if it fails, the defaults.
export function useTreePrefs(): TreePrefs {
  const q = useQuery<WorkTreePrefs, ApiError>({ queryKey: PREFS, queryFn: () => apiGet<WorkTreePrefs>("prefs/work-tree") });
  return {
    group: isGrouping(q.data?.group) ? q.data.group : DEFAULT_PREFS.group,
    sort: isSorting(q.data?.sort) ? q.data.sort : DEFAULT_PREFS.sort,
  };
}

// useSaveTreePrefs saves them (PUT api/prefs/work-tree): the tree takes
// them at once, and a refused save goes back and says so.
export function useSaveTreePrefs() {
  const client = useQueryClient();
  return useMutation<void, ApiError, TreePrefs, { before?: WorkTreePrefs }>({
    mutationFn: (p) => apiPut("prefs/work-tree", p),
    onMutate: async (p) => {
      await client.cancelQueries({ queryKey: PREFS });
      const before = client.getQueryData<WorkTreePrefs>(PREFS);
      client.setQueryData<WorkTreePrefs>(PREFS, p);
      return { before };
    },
    onError: (e, _p, ctx) => {
      client.setQueryData(PREFS, ctx?.before);
      notifications.show({ color: "red", message: `Couldn't save the tree's grouping: ${e.message}` });
    },
  });
}
