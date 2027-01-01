import { Loader, Select, TextInput } from "@mantine/core";
import { useState, type MouseEvent } from "react";
import { Link } from "react-router";
import type { WorkTreeRow, WorkUnit } from "../../api/types";
import { Problem } from "../../Problem";
import { NothingInScope } from "../../scope/NothingInScope";
import { NewItem } from "../NewItem";
import { useSaveTreePrefs, useTreePrefs, useWorkTree, workTabPath } from "./api";
import { CLOSED, groups, GROUPINGS, isGrouping, isSorting, placeColor, placeOf, placeText, SORTINGS, type Group, type Grouping, type Node } from "./model";
import "./tree.css";
import { FoldedIcon, UnfoldedIcon } from "../../icons";

// FOLDS is where the browser keeps which groups are folded, by grouping and
// group; a group it has no word on starts folded as the map's lists do: Done,
// Needs planning, and Canceled.
const FOLDS = "jam-work-folds";

function storedFolds(): Record<string, boolean> {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(FOLDS) ?? "{}");
    return v && typeof v === "object" ? v as Record<string, boolean> : {};
  } catch {
    return {};
  }
}

const foldKey = (group: Grouping, id: string) => `${group}:${id}`;

// WorkTree is the Work tab's tree (the architecture book's stage page, "The
// work tree"; manual concepts/work.md, "The tree"): the units of projects,
// the member's in scope (undefined until the scope loads), searched, grouped,
// and sorted; by state, as the map's lists group them, with Done, Needs
// planning, and Canceled folded, and Done and Canceled asked for only when
// one is unfolded or the person searches. A row links to its unit in the tab,
// keeping search (?books=all); selected is the one open. With onOpen, as in
// the stage's flyout, a click on a row peeks at its unit and a double-click
// opens it in a tab, in place of the link. New work item… at its foot opens
// the New item form in a dialog, and Create opens the new unit (onCreated).
export function WorkTree({ projects, selected, search = "", onOpen, onCreated }: {
  projects?: string[]; selected?: string; search?: string; onOpen?: OnOpen; onCreated: (u: WorkUnit) => void;
}) {
  const prefs = useTreePrefs();
  const save = useSaveTreePrefs();
  const [query, setQuery] = useState("");
  const [folds, setFolds] = useState(storedFolds);
  const [creating, setCreating] = useState(false);
  const folded = (g: Group) => folds[foldKey(prefs.group, g.id)] ?? g.folded;
  const searching = query.trim() !== "";
  const wantClosed = searching || (prefs.group === "state" && [...CLOSED].some((s) => folds[foldKey("state", s)] === false));
  const q = useWorkTree(projects ?? [], wantClosed, !!projects?.length);
  const fold = (g: Group) => {
    const next = { ...folds, [foldKey(prefs.group, g.id)]: !folded(g) };
    setFolds(next);
    try {
      localStorage.setItem(FOLDS, JSON.stringify(next));
    } catch {
      // a browser that won't store keeps the folds for the page only
    }
  };

  let body;
  if (!projects) body = <Loader m="md" size="sm" />;
  else if (projects.length === 0) body = <NothingInScope />;
  else if (q.isPending) body = <Loader m="md" size="sm" />;
  else if (!q.data) body = <Problem error={q.error!} here={workTabPath()} />;
  else {
    const gs = groups(q.data.units, prefs.group, prefs.sort, query);
    const empty = gs.every((g) => g.count === 0);
    body = (
      <>
        {gs.map((g) => {
          // While searching, every group shows what matched.
          const open = searching || !folded(g);
          const rows = <Rows nodes={g.nodes} selected={selected} search={search} onOpen={onOpen} />;
          if (!g.id) return <div key="all">{rows}</div>;
          return (
            <section key={g.id} aria-label={g.label} className="wt-group">
              <h3 className="hdr wt-hdr">
                <button type="button" aria-expanded={open} onClick={() => fold(g)} disabled={searching}>
                  {open ? <UnfoldedIcon className="wt-caret" /> : <FoldedIcon className="wt-caret" />}
                  {prefs.group === "state" && <span className="dot" style={{ background: placeColor(g.id) }} aria-hidden />}
                  {g.label}
                  {(!g.closed || wantClosed) && <span className="wt-count">{g.count}</span>}
                </button>
              </h3>
              {open && rows}
            </section>
          );
        })}
        {empty && <p className="dim pad">{searching ? "Nothing matches." : "No work yet."}</p>}
      </>
    );
  }

  return (
    <nav aria-label="Work" className="wt">
      <div className="wt-tools">
        <TextInput size="xs" placeholder="Search by key or title" aria-label="Search work" value={query}
          onChange={(e) => setQuery(e.currentTarget.value)} />
        <div className="wt-picks">
          <Select size="xs" label="Group" allowDeselect={false} data={GROUPINGS} value={prefs.group}
            onChange={(v) => isGrouping(v) && save.mutate({ ...prefs, group: v })} comboboxProps={{ withinPortal: true }} />
          <Select size="xs" label="Sort" allowDeselect={false} data={SORTINGS} value={prefs.sort}
            onChange={(v) => isSorting(v) && save.mutate({ ...prefs, sort: v })} comboboxProps={{ withinPortal: true }} />
        </div>
      </div>
      <div className="wt-body">{body}</div>
      {!!projects?.length && (
        <div className="wt-foot">
          <button type="button" className="btn" onClick={() => setCreating(true)}>New work item…</button>
        </div>
      )}
      <NewItem projects={projects ?? []} opened={creating} onClose={() => setCreating(false)} onCreated={onCreated} />
    </nav>
  );
}

// OnOpen opens a unit in a peek or a tab (the stage's useStage().open).
export type OnOpen = (key: string, how: "peek" | "tab") => void;

// Rows are nodes as a list, each node's children in a list under it.
function Rows({ nodes, selected, search, onOpen }: { nodes: Node[]; selected?: string; search: string; onOpen?: OnOpen }) {
  if (nodes.length === 0) return null;
  return (
    <ul className="wt-rows">
      {nodes.map((n) => (
        <li key={n.row.key}>
          <Row row={n.row} selected={n.row.key === selected} search={search} onOpen={onOpen} />
          <Rows nodes={n.children} selected={selected} search={search} onOpen={onOpen} />
        </li>
      ))}
    </ul>
  );
}

// Row is one unit: its status's color on the map, its key and title, a dot
// when it needs the viewer, and its work log's unread count; blocked or
// waiting, what it waits on in its status's color, as the map's lists say it.
// With onOpen, a plain click peeks and a double-click opens a tab; a click
// with a modifier (a new browser tab) still follows the link.
function Row({ row, selected, search, onOpen }: { row: WorkTreeRow; selected: boolean; search: string; onOpen?: OnOpen }) {
  const place = placeOf(row);
  const plain = (e: MouseEvent) => e.button === 0 && !(e.metaKey || e.ctrlKey || e.shiftKey || e.altKey);
  const opens = onOpen && {
    onClick: (e: MouseEvent) => { if (plain(e)) { e.preventDefault(); onOpen(row.key, "peek"); } },
    onDoubleClick: (e: MouseEvent) => { if (plain(e)) { e.preventDefault(); onOpen(row.key, "tab"); } },
  };
  return (
    <Link to={workTabPath(row.key, search)} {...opens} className={selected ? "row wt-row on" : "row wt-row"} aria-current={selected ? "page" : undefined}
      title={`${row.key} ${row.title} (${row.status.replace("-", " ")})`}>
      <span className="dot" style={{ background: placeColor(place) }} aria-hidden />
      <span className="id">{row.key}</span>
      <span className="t">
        {row.title}
        {(place === "blocked" || place === "waiting") && !!row.waitsOn?.length &&
          <span className="why" style={{ color: placeText(place) }}>waits on {row.waitsOn.join(", ")}</span>}
      </span>
      {row.needsYou && <span className="dot wt-needs" role="img" aria-label="Needs you" />}
      {row.unread > 0 && <span className="wt-unread" aria-label={`${row.unread} unread`}>{row.unread}</span>}
    </Link>
  );
}
