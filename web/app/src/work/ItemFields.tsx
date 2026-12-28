import { MultiSelect, Select, Stack, TagsInput, Textarea, TextInput } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import { apiGet, type ApiError } from "../api/client";
import type { TreeBooksView, WorkCreate, WorkEditFields, WorkList, WorkPage, WorkUnit } from "../api/types";

// A unit's item fields as Edit and New item have them (the architecture
// book's work-units.md#the-page): its title, body, priority, labels, pages,
// owner, lane, parent, and blockers, each unit picked by its key or title and
// each page by its title.

// ItemValues are the form's values; "" is none.
export type ItemValues = {
  title: string;
  body: string;
  priority: string; // "0" (none) to "4"
  labels: string[];
  pages: string[]; // page ids
  owner: string;
  lane: string;
  parent: string; // a key
  blockers: string[]; // keys
};

// PRIORITIES are the priorities by number; 0 is none.
export const PRIORITIES: Record<number, string> = { 0: "None", 1: "Urgent", 2: "High", 3: "Medium", 4: "Low" };
// LANES are the lanes; none is "none" in the menu, "" in the values.
const LANES = [{ value: "none", label: "None" }, { value: "autonomous", label: "Autonomous" }, { value: "attended", label: "Attended" }];
// MAX_PAGES is the most pages a unit names (MaxUnitPages).
const MAX_PAGES = 20;

// itemValues are unit u's values, or a new unit's.
export function itemValues(u?: WorkUnit): ItemValues {
  return {
    title: u?.title ?? "", body: u?.body ?? "", priority: String(u?.priority ?? 0), labels: u?.labels ?? [],
    pages: u?.pages.map((p) => p.id) ?? [],
    owner: u?.owner ?? "", lane: u?.lane ?? "", parent: u?.parent?.key ?? "", blockers: u?.blockers.map((b) => b.key) ?? [],
  };
}

const same = (a: string[], b: string[]) => a.length === b.length && a.every((x, i) => x === b[i]);

// editFields are the fields v changes from u's (item_edit): blockers,
// labels and pages as whole lists; {} when it changes none.
export function editFields(u: WorkUnit, v: ItemValues): WorkEditFields {
  const was = itemValues(u);
  const f: WorkEditFields = {};
  if (v.title.trim() !== was.title) f.title = v.title.trim();
  if (v.body !== was.body) f.body = v.body;
  if (v.priority !== was.priority) f.priority = Number(v.priority);
  if (!same(v.labels, was.labels)) f.labels = v.labels;
  if (!same(v.pages, was.pages)) f.pages = v.pages;
  if (v.owner.trim() !== was.owner) f.owner = v.owner.trim();
  if (v.lane !== was.lane) f.lane = v.lane;
  if (v.parent !== was.parent) f.parent = v.parent;
  if (!same(v.blockers, was.blockers)) f.blockers = v.blockers;
  return f;
}

// createFields is v as item_create's request, the fields left empty left out.
export function createFields(v: ItemValues): WorkCreate {
  const c: WorkCreate = { title: v.title.trim() };
  if (v.body.trim()) c.body = v.body;
  if (v.parent) c.parent = v.parent;
  if (v.blockers.length) c.blockers = v.blockers;
  if (v.priority !== "0") c.priority = Number(v.priority);
  if (v.labels.length) c.labels = v.labels;
  if (v.pages.length) c.pages = v.pages;
  if (v.owner.trim()) c.owner = v.owner.trim();
  if (v.lane) c.lane = v.lane;
  return c;
}

// ItemFields is the form's fields. project is whose units the parent and
// the blockers are picked from (item_list), and whose books the pages;
// self, the unit edited, is left out of the units; pages are the pages it
// names, by their titles.
export function ItemFields({ project, self, pages = [], value: v, onChange }: {
  project: string;
  self?: string;
  pages?: WorkPage[];
  value: ItemValues;
  onChange: (v: ItemValues) => void;
}) {
  const units = useQuery<WorkList, ApiError>({
    queryKey: ["work-items", project],
    queryFn: () => apiGet<WorkList>(`projects/${encodeURIComponent(project)}/work`),
    enabled: project !== "",
  });
  // Every unit is offered as its key and title; one picked already stays
  // offered when the list doesn't have it.
  const options = (units.data?.items ?? []).filter((i) => i.key !== self).map((i) => ({ value: i.key, label: `${i.key} ${i.title}` }));
  for (const k of [v.parent, ...v.blockers]) {
    if (k && !options.some((o) => o.value === k)) options.push({ value: k, label: k });
  }
  // The books, for the Pages picker: read once when the form opens, not
  // polled as useBooks is (its key, so a books view's read serves it).
  const books = useQuery<TreeBooksView, ApiError>({
    queryKey: ["books", project],
    queryFn: () => apiGet<TreeBooksView>(`projects/${encodeURIComponent(project)}/books`),
    enabled: project !== "",
  });
  // Every page is offered by its title, under its book's; one picked already
  // stays offered when the books don't have it, by the title the unit has
  // for it, else its id.
  const bookTitle = new Map((books.data?.books ?? []).map((b) => [b.folder, b.title || b.name || b.folder]));
  const pageGroups = new Map<string, { value: string; label: string }[]>();
  const offered = new Set<string>();
  for (const p of books.data?.pages ?? []) {
    const group = bookTitle.get(p.book) ?? p.book;
    pageGroups.set(group, [...(pageGroups.get(group) ?? []), { value: p.id, label: p.title || p.id }]);
    offered.add(p.id);
  }
  const missing = v.pages.filter((id) => !offered.has(id))
    .map((id) => ({ value: id, label: pages.find((p) => p.id === id)?.title || id }));
  const pageOptions = [...pageGroups].map(([group, items]) => ({ group, items }));
  if (missing.length) pageOptions.push({ group: "Not in the books", items: missing });
  const set = (over: Partial<ItemValues>) => onChange({ ...v, ...over });
  return (
    <Stack gap="sm">
      <TextInput label="Title" required value={v.title} onChange={(e) => set({ title: e.currentTarget.value })} data-autofocus />
      <Textarea label="Body" description="Markdown" autosize minRows={3} maxRows={14} value={v.body}
        onChange={(e) => set({ body: e.currentTarget.value })} />
      <Select label="Priority" allowDeselect={false} value={v.priority} onChange={(p) => set({ priority: p ?? "0" })}
        data={Object.entries(PRIORITIES).map(([value, label]) => ({ value, label }))} />
      <TagsInput label="Labels" value={v.labels} onChange={(labels) => set({ labels })} />
      <MultiSelect label="Pages" searchable value={v.pages} onChange={(p) => set({ pages: p })}
        data={pageOptions} maxValues={MAX_PAGES} nothingFoundMessage="No such page" />
      <TextInput label="Owner" description="user:<name> or session:<name>" value={v.owner} onChange={(e) => set({ owner: e.currentTarget.value })} />
      <Select label="Lane" allowDeselect={false} value={v.lane || "none"}
        onChange={(lane) => set({ lane: !lane || lane === "none" ? "" : lane })} data={LANES} />
      <Select label="Parent" searchable clearable placeholder="None" value={v.parent || null} onChange={(p) => set({ parent: p ?? "" })}
        data={options} nothingFoundMessage="No such unit" />
      <MultiSelect label="Blockers" searchable value={v.blockers} onChange={(blockers) => set({ blockers })}
        data={options} nothingFoundMessage="No such unit" />
    </Stack>
  );
}
