import { Anchor, Badge, Group, Stack, Text, Title } from "@mantine/core";
import type { BookCheck, BookRequestEntry, BookRevision, StatusView } from "../api/types";
import { statusPath } from "../paths";
import { STATUS, statusOf } from "../status/statuses";
import { useStatus } from "../status/StatusPage";
import { BooksLink } from "./where";

// PagePanel is the page's side panel: its label and its district on the map,
// the tickets labeled with the page and their statuses (from the status API),
// the open requests with an anchor in it and their states, and its revisions
// with their commits. The district opens the status page with its window
// open, and a ticket its card there.
export function PagePanel({ project, label, requests, revisions, requestHref }: {
  project: string;
  label: string; // "" for a page a request adds
  requests: BookRequestEntry[];
  revisions?: BookRevision[]; // none: the page has no revisions to show
  requestHref: (id: string) => string; // the page with the request applied
}) {
  const status = useStatus(project);
  return (
    <Stack gap="md" className="book-panel" component="aside" aria-label="Page">
      <section>
        <Title order={6}>Label</Title>
        {label ? <Text size="sm" ff="monospace">{label}</Text> : <Text size="sm" c="dimmed">None yet: a request adds this page.</Text>}
      </section>
      {label && status.data && <OnTheMap project={project} label={label} v={status.data} />}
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
      {revisions && (
        <section>
          <Title order={6}>Revisions</Title>
          {revisions.length === 0
            ? <Text size="sm" c="dimmed">None.</Text>
            : (
              <ul>
                {[...revisions].reverse().map((r) => (
                  <li key={r.n}>
                    <Text span size="sm">{r.n}</Text>{" · "}
                    <Text span size="sm" ff="monospace" title={r.commit}>{r.commit.slice(0, 8)}</Text>{" · "}
                    <Text span size="sm" c="dimmed">{new Date(r.at).toLocaleDateString()}</Text>
                  </li>
                ))}
              </ul>
            )}
        </section>
      )}
    </Stack>
  );
}

// OnTheMap is the page's district, and the tickets labeled with it.
function OnTheMap({ project, label, v }: { project: string; label: string; v: StatusView }) {
  const district = v.map?.districts.find((d) => d.pages.some((g) => globMatch(g, label)));
  const tickets = v.tickets.filter((t) => t.pages.some((p) => p.label === label) || t.labels.includes(`page:${label}`));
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

// globMatch is Go's path.Match, as the status view places a ticket by its
// page: label: * matches a run of characters but /, ? one, and [...] a class.
export function globMatch(glob: string, s: string): boolean {
  let re = "";
  for (let i = 0; i < glob.length; i++) {
    const c = glob[i]!;
    if (c === "*") re += "[^/]*";
    else if (c === "?") re += "[^/]";
    else if (c === "\\" && i + 1 < glob.length) re += `\\${glob[++i]}`;
    else if (c === "[") {
      const end = glob.indexOf("]", i + 2);
      if (end < 0) return false;
      re += `[${glob.slice(i + 1, end)}]`;
      i = end;
    } else re += c.replace(/[.*+?^${}()|[\]\\/]/g, "\\$&");
  }
  try {
    return new RegExp(`^${re}$`).test(s);
  } catch {
    return false;
  }
}
