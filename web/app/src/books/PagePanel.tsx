import { Anchor, Badge, Group, Stack, Text, Title } from "@mantine/core";
import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { apiGet, type ApiError } from "../api/client";
import type { TreeField } from "../api/tree";
import type { BookCheck, BookPageHistory, StatusView, TreeNavEntry, TreeRequestEntry } from "../api/types";
import { statusPath } from "../paths";
import { cover } from "../status/coverage";
import { STATUS, statusOf } from "../status/statuses";
import { useStatus } from "../status/view";
import { BooksLink } from "./where";

// usePageHistory is GET …/books/pages/{page}/history: the applied specs that
// touched the page, newest first (the architecture book's stage page, "Page
// details").
export const usePageHistory = (project: string, page: string) => useQuery<BookPageHistory, ApiError>({
  queryKey: ["books", project, "history", page],
  queryFn: () => apiGet<BookPageHistory>(`projects/${encodeURIComponent(project)}/books/pages/${encodeURIComponent(page)}/history`),
});

// PageDetails is the page's details, under the page (the architecture book's
// stage page, "Page details"), in this order: its front matter, its district
// on the map, the units whose pages name it and their statuses (from the
// status API), the open requests that change it with their states and Check,
// and its history. The district opens the status page with its window open. A
// unit or a spec calls onItem with its key, which opens it in the floating
// work item dialog; with no onItem, as the status page's Board shows the
// view, a unit links to its card there and an open spec to the page in its
// version (requestHref).
export function PageDetails({ project, page, front, navs, requests, onItem, requestHref }: {
  project: string;
  page: string; // its id
  front: TreeField[]; // its front matter in the version shown
  navs: TreeNavEntry[][]; // the books' navs, which place it in a district
  requests: TreeRequestEntry[];
  onItem?: (key: string) => void;
  requestHref: (id: string) => string; // the page with the request applied
}) {
  const status = useStatus(project);
  const history = usePageHistory(project, page);
  const item = (key: string, href = `${statusPath(project)}?ticket=${encodeURIComponent(key)}`) => (onItem
    ? <Anchor component="button" type="button" size="sm" onClick={() => onItem(key)}>{key}</Anchor>
    : <Anchor component={BooksLink} to={href} size="sm">{key}</Anchor>);
  return (
    <Stack gap="md" className="book-panel book-details" component="aside" aria-label="Page details">
      <section>
        <Title order={6}>Front matter</Title>
        {front.length === 0
          ? <Text size="sm" c="dimmed">No front matter.</Text>
          : (
            <ul aria-label="Front matter">
              {front.map((f) => <li key={f.key}><Text span size="sm" ff="monospace">{f.key}: {f.value}</Text></li>)}
            </ul>
          )}
      </section>
      {status.data && <OnTheMap project={project} page={page} navs={navs} v={status.data} item={item} />}
      <section>
        <Title order={6}>Specs</Title>
        {requests.length === 0
          ? <Text size="sm" c="dimmed">No open spec changes this page.</Text>
          : (
            <ul aria-label="Open specs">
              {requests.map((r) => (
                <li key={r.id}>
                  {item(r.id, requestHref(r.id))}{r.title && <Text span size="sm">: {r.title}</Text>}
                  {" "}<Badge size="xs" variant="light" color="gray">{r.lifecycle}</Badge>
                  {" "}<Badge size="xs" variant="light" color={stateOf(r.state).color}>{stateOf(r.state).text}</Badge>
                </li>
              ))}
            </ul>
          )}
      </section>
      <section>
        <Title order={6}>History</Title>
        {!history.data
          ? <Text size="sm" c="dimmed">{history.error ? `The history didn't load: ${history.error.message}` : "Loading…"}</Text>
          : history.data.specs.length === 0
            ? <Text size="sm" c="dimmed">No spec has landed on this page.</Text>
            : (
              <ul aria-label="History">
                {history.data.specs.map((s) => (
                  <li key={s.id}>
                    {item(s.id)}{s.title && <Text span size="sm">: {s.title}</Text>}
                    {s.applied && <Text span size="xs" c="dimmed"> · <time dateTime={s.applied}>{s.applied.slice(0, 10)}</time></Text>}
                  </li>
                ))}
              </ul>
            )}
      </section>
    </Stack>
  );
}

// OnTheMap is the page's district (cover), and the units whose pages name it.
function OnTheMap({ project, page, navs, v, item }: {
  project: string; page: string; navs: TreeNavEntry[][]; v: StatusView; item: (key: string, href?: string) => ReactNode;
}) {
  const id = v.map && cover(v.map, navs, [page]).get(page);
  const district = v.map?.districts.find((d) => d.id === id);
  const units = v.tickets.filter((t) => t.pages.some((p) => p.id === page));
  return (
    <>
      <section>
        <Title order={6}>District</Title>
        {district
          ? <Anchor component={BooksLink} to={`${statusPath(project)}?district=${encodeURIComponent(district.id)}`} size="sm">{district.name}</Anchor>
          : <Text size="sm" c="dimmed">On no district of the map.</Text>}
      </section>
      <section>
        <Title order={6}>Work</Title>
        {units.length === 0
          ? <Text size="sm" c="dimmed">No unit of work names this page.</Text>
          : (
            <ul aria-label="Work">
              {units.map((t) => (
                <li key={t.identifier}>
                  <Group gap={6} wrap="nowrap" align="baseline">
                    <span className="dot" style={{ background: STATUS[statusOf(t)].color }} aria-hidden />
                    {item(t.identifier)}
                    <Text size="sm" lineClamp={1} title={t.title}>{t.title}</Text>
                    <Badge size="xs" variant="light" color="gray">{t.state}</Badge>
                  </Group>
                </li>
              ))}
            </ul>
          )}
      </section>
    </>
  );
}

// stateOf is a request's Check state, in a word.
export function stateOf(s?: BookCheck): { text: string; color: string } {
  if (!s) return { text: "no state", color: "gray" };
  if (s.errors) return { text: "errors", color: "red" };
  if (s.conflicts.length) return { text: "conflicts", color: "red" };
  if (s.stale.length) return { text: "stale", color: "orange" };
  if (s.blockedBy.length) return { text: "blocked", color: "orange" };
  if (s.notAfter.length) return { text: "not after", color: "orange" };
  if (s.deadLinks.length) return { text: "dead links", color: "orange" };
  return s.ready ? { text: "ready", color: "green" } : { text: "not ready", color: "gray" };
}
