import { Anchor, Badge, Group, Stack, Text, Title } from "@mantine/core";
import type { BookCheck, StatusView, TreeNavEntry, TreeRequestEntry } from "../api/types";
import { statusPath } from "../paths";
import { cover } from "../status/coverage";
import { STATUS, statusOf } from "../status/statuses";
import { useStatus } from "../status/StatusPage";
import { BooksLink } from "./where";

// PagePanel is the page's side panel: its label and its district on the map,
// the tickets labeled with the page and their statuses (from the status API),
// and the open requests that change it and their states. The district opens
// the status page with its window open, and a ticket its card there.
export function PagePanel({ project, page, navs, label, requests, requestHref }: {
  project: string;
  page: string; // its id
  navs: TreeNavEntry[][]; // the books' navs, which place it in a district
  label: string; // "" for a page a request adds
  requests: TreeRequestEntry[];
  requestHref: (id: string) => string; // the page with the request applied
}) {
  const status = useStatus(project);
  return (
    <Stack gap="md" className="book-panel" component="aside" aria-label="Page">
      <section>
        <Title order={6}>Label</Title>
        {label ? <Text size="sm" ff="monospace">{label}</Text> : <Text size="sm" c="dimmed">None yet: a request adds this page.</Text>}
      </section>
      {status.data && <OnTheMap project={project} page={page} navs={navs} label={label} v={status.data} />}
      <section>
        <Title order={6}>Requests</Title>
        {requests.length === 0
          ? <Text size="sm" c="dimmed">No open request changes this page.</Text>
          : (
            <ul>
              {requests.map((r) => (
                <li key={r.id}>
                  <Anchor component={BooksLink} to={requestHref(r.id)} size="sm">{r.id}</Anchor>{r.title && <Text span size="sm">: {r.title}</Text>}
                  {" "}<Badge size="xs" variant="light" color={stateOf(r.state).color}>{stateOf(r.state).text}</Badge>
                </li>
              ))}
            </ul>
          )}
      </section>
    </Stack>
  );
}

// OnTheMap is the page's district (cover), and the tickets labeled with it.
function OnTheMap({ project, page, navs, label, v }: { project: string; page: string; navs: TreeNavEntry[][]; label: string; v: StatusView }) {
  const id = v.map && cover(v.map, navs, [page]).get(page);
  const district = v.map?.districts.find((d) => d.id === id);
  const tickets = label ? v.tickets.filter((t) => t.pages.some((p) => p.label === label) || t.labels.includes(`page:${label}`)) : [];
  return (
    <>
      <section>
        <Title order={6}>District</Title>
        {district
          ? <Anchor component={BooksLink} to={`${statusPath(project)}?district=${encodeURIComponent(district.id)}`} size="sm">{district.name}</Anchor>
          : <Text size="sm" c="dimmed">On no district of the map.</Text>}
      </section>
      <section>
        <Title order={6}>Tickets</Title>
        {tickets.length === 0
          ? <Text size="sm" c="dimmed">No ticket is labeled with this page.</Text>
          : (
            <ul>
              {tickets.map((t) => (
                <li key={t.identifier}>
                  <Group gap={6} wrap="nowrap" align="baseline">
                    <span className="dot" style={{ background: STATUS[statusOf(t)].color }} aria-hidden />
                    <Anchor component={BooksLink} to={`${statusPath(project)}?ticket=${encodeURIComponent(t.identifier)}`} size="sm">{t.identifier}</Anchor>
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
