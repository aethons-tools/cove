import { ActionIcon, Anchor, Avatar, Badge, Group, Menu, Text, useMantineColorScheme } from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { useQuery } from "@tanstack/react-query";
import type { MouseEvent, ReactNode } from "react";
import { Link, useLocation, useParams } from "react-router";
import { apiGet, POLL_MS, type ApiError } from "../api/client";
import type { Bootstrap, NavTab, WorkTree } from "../api/types";
import { APP, booksPath, statusPath } from "../paths";
import { ConnectedApps } from "../account/ConnectedApps";
import { SoundsSettings } from "../sounds/SoundsSettings";
import { PushToggle } from "../push/PushToggle";
import { usePush } from "../push/usePush";
import { realEnv, signOutDevice } from "../push/push";
import { ScopePicker } from "./ScopePicker";
import { useRail } from "../rail/useRail";
import { inScope, scoped, statusProject } from "../scope/scope";
import { useScope } from "../scope/useScope";
import "../rail/rail.css";

// BarTab is a title-bar tab: the server's, with the user area's needs-you
// dot and project menu.
export type BarTab = NavTab & {
  dot?: boolean; // an orange dot: something under the tab needs the viewer
  projects?: { name: string; href: string }[]; // a menu opening another project
  onClick?: (e: MouseEvent) => void; // before the link: preventDefault keeps it
};

export type TitleBarProps = {
  brand: string;
  tabs: BarTab[];
  mount: string; // the area's mount: a tab under it is a client-side link
  current?: string; // the open tab's key
  name: string;
  initial: string;
  roles: string;
  menu: ReactNode; // the principal menu's items
  start?: ReactNode; // before the brand (a narrow screen's ☰)
  home?: string; // the brand links here, a client-side link under mount
  search?: ReactNode; // before the theme toggle
  scope?: ReactNode; // after the brand (the user area's scope picker)
  manual?: boolean; // the ? button: the Jam serves the manual at /app/manual/
};

// TitleBar is both areas' header: brand, scope picker, tabs, theme toggle,
// manual link, principal menu.
export function TitleBar({ brand, tabs, mount, current, name, initial, roles, menu, start, home, search, scope, manual }: TitleBarProps) {
  const { colorScheme, setColorScheme } = useMantineColorScheme();
  const next = colorScheme === "dark" ? "light" : colorScheme === "light" ? "auto" : "dark";
  return (
    <Group h="100%" px="md" justify="space-between" wrap="nowrap">
      <Group gap="lg" wrap="nowrap">
        {start}
        {home
          ? <Anchor component={Link} to={home} fw={600} c="inherit" underline="never">{brand}</Anchor>
          : <Text fw={600}>{brand}</Text>}
        {scope}
        <Group gap="xs" component="nav" aria-label="Tabs" wrap="nowrap">
          {tabs.map((t) => {
            const inner = (
              <>
                {t.label}
                {t.dot && <span className="rail-needs" style={{ marginLeft: 6 }} role="img" title="Needs you" aria-label="Needs you">●</span>}
                {t.badge > 0 && (
                  <Badge ml={6} size="sm" color={t.badgeRed ? "red" : "yellow"} aria-label={t.badgeTitle || `${t.badge}`}>{t.badge}</Badge>
                )}
              </>
            );
            const here = t.key === current ? "page" : undefined;
            const link = t.href.startsWith(mount)
              ? <Anchor key={t.key} component={Link} to={t.href} onClick={t.onClick} size="sm" underline="never" fw={here ? 600 : undefined} aria-current={here}>{inner}</Anchor>
              : <Anchor key={t.key} href={t.href} size="sm" underline="never" aria-current={here}>{inner}</Anchor>;
            if (!t.projects?.length) return link;
            return (
              <Group key={t.key} gap={2} wrap="nowrap">
                {link}
                <Menu position="bottom-start">
                  <Menu.Target>
                    <ActionIcon variant="subtle" size="xs" aria-label={`${t.label}: open another project`}>▾</ActionIcon>
                  </Menu.Target>
                  <Menu.Dropdown>
                    {t.projects.map((p) => <Menu.Item key={p.name} component={Link} to={p.href}>{p.name}</Menu.Item>)}
                  </Menu.Dropdown>
                </Menu>
              </Group>
            );
          })}
        </Group>
      </Group>
      <Group gap="sm" wrap="nowrap">
        {search}
        <ActionIcon variant="subtle" aria-label={`Theme: ${colorScheme} (switch to ${next})`} onClick={() => setColorScheme(next)}>
          {colorScheme === "dark" ? "☾" : colorScheme === "light" ? "☀" : "◐"}
        </ActionIcon>
        {manual && (
          <ActionIcon variant="subtle" component="a" href="/app/manual/" target="_blank" rel="noopener" aria-label="Manual">?</ActionIcon>
        )}
        <Menu position="bottom-end">
          <Menu.Target>
            <ActionIcon variant="subtle" radius="xl" aria-label="Account"><Avatar size="sm" radius="xl">{initial}</Avatar></ActionIcon>
          </Menu.Target>
          <Menu.Dropdown>
            <Menu.Label>{name} · {roles}</Menu.Label>
            {menu}
          </Menu.Dropdown>
        </Menu>
      </Group>
    </Group>
  );
}

// currentTab is the user area's tab open at pathname: a project's Books view
// (p/<project>/books…), its Map (any other page under p/), Work (work…, and
// an old w/<key> link), or Comms.
export function currentTab(pathname: string): string {
  const path = pathname.slice(APP.length);
  if (/^p\/[^/]+\/books(\/|$)/.test(path)) return "books";
  if (path.startsWith("p/")) return "map";
  if (/^(work|w)(\/|$)/.test(path)) return "work";
  return "comms";
}

// useWorkNeedsYou reports whether a row of the work tree of projects needs
// the viewer (GET api/work, as the Work tab reads it). Until the scope has
// loaded there are no projects, and none ask for no tree. Its key starts
// with "work", so a `changed` event refetches it.
function useWorkNeedsYou(projects: string[]): boolean {
  const q = new URLSearchParams(projects.map((p) => ["project", p])).toString();
  const { data } = useQuery<WorkTree, ApiError>({
    queryKey: ["work", "tree", q],
    queryFn: () => apiGet<WorkTree>(`work?${q}`),
    refetchInterval: POLL_MS,
    enabled: projects.length > 0,
  });
  return !!data?.units.some((u) => u.needsYou);
}

// DockBar is what the dock, where it's drawn, does in the title bar
// (member-tabs.md, The address): the open tab is the active panel's, a click
// on a tab brings forward its panel that was active last, opening its route
// only when none of its panels is open, and the menu has Reset layout.
export interface DockBar {
  current?: string; // the active panel's tab; undefined: the route's
  bring(tab: string): boolean; // false when none of tab's panels is open
  reset(): void;
}

// MEMBER_TABS are the member tabs, which a narrow screen's title bar leaves
// out: its ☰ opens the drawer instead (the architecture book's stage page,
// Narrow screens).
const MEMBER_TABS = new Set(["map", "books", "work", "comms"]);

// DrawerToggle is a narrow screen's drawer, as the title bar's ☰ toggles it.
export interface DrawerToggle {
  opened: boolean;
  toggle(): void;
}

// UserTitleBar is the user area's: it has the scope picker, and its menu has this device's Notifications
// and Sounds, and Sign out unsubscribes the device from push first. Its
// Map and Books tabs follow the scope: a picker change moves them at once,
// and with more than one of the member's projects in scope a menu on each
// opens another. Work carries a dot while a row of the work tree in scope
// needs the viewer, Comms while a conversation of the rail's Me in scope
// does (member-tabs.md, The tabs); work logs are Work's. With drawer,
// on a narrow screen, ☰ takes the member tabs' place, carrying either dot,
// and the brand opens the user area.
export function UserTitleBar({ boot, dock, drawer }: { boot: Bootstrap; dock?: DockBar; drawer?: DrawerToggle }) {
  const { pathname } = useLocation();
  const { channel } = useParams();
  const { data: scope } = useScope();
  const { data: rail } = useRail(channel);
  // Until the scope has loaded (or if it fails), the server's link stands.
  const status = scope ? statusProject(boot.projects, scope) : "";
  const theirs = scope ? boot.projects.filter((p) => inScope(scope, p)) : [];
  const workDot = useWorkNeedsYou(theirs);
  const commsDot = !!rail && scoped(rail, scope).me.some((r) => r.needsYou && r.kind !== "work");
  // Map and Books open the same project.
  const tabs = boot.tabs.filter((t) => !drawer || !MEMBER_TABS.has(t.key)).map((t): BarTab => {
    const at = t.key === "map" ? statusPath : t.key === "books" ? booksPath : undefined;
    if (at) {
      return {
        ...t,
        href: status !== "" ? at(status) : t.href,
        projects: theirs.length > 1 ? theirs.map((p) => ({ name: p, href: at(p) })) : undefined,
      };
    }
    if (t.key === "work") return { ...t, dot: workDot };
    if (t.key === "comms") return { ...t, dot: commsDot };
    return t;
  }).map((t): BarTab => (!dock ? t : {
    ...t,
    onClick: (e) => {
      if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return; // a new tab: just the link
      if (dock.bring(t.key)) e.preventDefault();
    },
  }));
  const [sounds, soundsDialog] = useDisclosure(false);
  const [apps, appsDialog] = useDisclosure(false);
  const push = usePush(boot);
  // Sign out on a shared device: unsubscribe it from push first, so the next
  // person here doesn't get this user's notifications (3 s at most).
  const signOut = async () => {
    let gone = false;
    const go = () => { if (!gone) { gone = true; location.href = "/app/auth/logout"; } };
    const timer = setTimeout(go, 3000);
    const env = realEnv();
    try { env.nav.clearAppBadge?.().catch(() => {}); } catch { /* unsupported */ }
    await signOutDevice(env, boot.user.id);
    clearTimeout(timer);
    go();
  };
  return (
    <>
      <TitleBar brand={boot.brand} tabs={tabs} mount={APP} home={drawer ? APP : undefined} start={drawer && (
        <ActionIcon variant="subtle" color="gray" aria-label="Lists" aria-expanded={drawer.opened} onClick={drawer.toggle} style={{ position: "relative", overflow: "visible" }}>
          <span aria-hidden>☰</span>
          {(workDot || commsDot) && (
            <span role="img" aria-label="Needs you" title="Needs you"
              style={{ position: "absolute", top: 2, right: 2, width: 8, height: 8, borderRadius: 4, background: "var(--mantine-color-orange-6)" }} />
          )}
        </ActionIcon>
      )} current={dock?.current ?? currentTab(pathname)} name={boot.user.name} initial={boot.user.initial} roles={boot.roles} manual={boot.manual} scope={<ScopePicker />} menu={
        <>
          <PushToggle push={push} />
          <Menu.Item onClick={soundsDialog.open}>Sounds…</Menu.Item>
          <Menu.Item onClick={appsDialog.open}>Connected apps…</Menu.Item>
          {dock && <Menu.Item onClick={dock.reset}>Reset layout</Menu.Item>}
          {boot.signOut && <Menu.Item component="a" href="/app/auth/logout" onClick={(e) => {
            if (e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return; // a new tab: just the link
            e.preventDefault();
            void signOut();
          }}>Sign out</Menu.Item>}
        </>
      } />
      <SoundsSettings opened={sounds} onClose={soundsDialog.close} />
      <ConnectedApps opened={apps} onClose={appsDialog.close} />
    </>
  );
}
