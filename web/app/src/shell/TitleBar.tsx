import { ActionIcon, Anchor, Avatar, Badge, Group, Menu, Text, Tooltip, useMantineColorScheme } from "@mantine/core";
import { useDisclosure } from "@mantine/hooks";
import { useQuery } from "@tanstack/react-query";
import type { ReactNode } from "react";
import { Link, useParams } from "react-router";
import { apiGet, POLL_MS, type ApiError } from "../api/client";
import type { Bootstrap, NavTab, WorkTree } from "../api/types";
import { APP } from "../paths";
import { ConnectedApps } from "../account/ConnectedApps";
import { SoundsSettings } from "../sounds/SoundsSettings";
import { PushToggle } from "../push/PushToggle";
import { usePush } from "../push/usePush";
import { realEnv, signOutDevice } from "../push/push";
import { ScopePicker } from "./ScopePicker";
import { useRail } from "../rail/useRail";
import { inScope, scoped } from "../scope/scope";
import { useScope } from "../scope/useScope";
import "../rail/rail.css";
import { MenuIcon, ThemeAutoIcon, ThemeDarkIcon, ThemeLightIcon } from "../icons";

export type TitleBarProps = {
  brand: string;
  tabs: NavTab[];
  mount: string; // the area's mount: a tab under it is a client-side link
  current?: string; // the open tab's key
  name: string;
  initial: string;
  roles: string;
  menu: ReactNode; // the principal menu's items
  start?: ReactNode; // before the brand (a narrow screen's ☰)
  home?: string; // the brand links here (a client-side link under mount)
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
        {home === undefined
          ? <Text fw={600}>{brand}</Text>
          : home.startsWith(mount)
            ? <Anchor component={Link} to={home} fw={600} c="inherit" underline="never">{brand}</Anchor>
            : <Anchor href={home} fw={600} c="inherit" underline="never">{brand}</Anchor>}
        {scope}
        <Group gap="xs" component="nav" aria-label="Tabs" wrap="nowrap">
          {tabs.map((t) => {
            const inner = (
              <>
                {t.label}
                {t.badge > 0 && (
                  <Badge ml={6} size="sm" color={t.badgeRed ? "red" : "yellow"} aria-label={t.badgeTitle || `${t.badge}`}>{t.badge}</Badge>
                )}
              </>
            );
            const here = t.key === current ? "page" : undefined;
            return t.href.startsWith(mount)
              ? <Anchor key={t.key} component={Link} to={t.href} size="sm" underline="never" fw={here ? 600 : undefined} aria-current={here}>{inner}</Anchor>
              : <Anchor key={t.key} href={t.href} size="sm" underline="never" aria-current={here}>{inner}</Anchor>;
          })}
        </Group>
      </Group>
      <Group gap="sm" wrap="nowrap">
        {search}
        <Tooltip label={`Switch the theme to ${next}`}>
          <ActionIcon variant="subtle" aria-label={`Theme: ${colorScheme} (switch to ${next})`} onClick={() => setColorScheme(next)}>
            {colorScheme === "dark" ? <ThemeDarkIcon size={20} /> : colorScheme === "light" ? <ThemeLightIcon size={20} /> : <ThemeAutoIcon size={20} />}
          </ActionIcon>
        </Tooltip>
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

// useWorkNeedsYou reports whether a row of the work tree of projects needs
// the viewer (GET api/work, as the stage's flyout reads it for its Work list). Until the scope has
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

// StageBar is what the stage, where it's drawn, puts in the title bar: the
// account menu's Reset layout (the stage page, The saved layouts).
export interface StageBar {
  reset(): void;
}

// DrawerToggle is a narrow screen's drawer, as the title bar's ☰ toggles it.
export interface DrawerToggle {
  opened: boolean;
  toggle(): void;
}

// UserTitleBar is the user area's: it has the scope picker, and its menu has
// this device's Notifications and Sounds, and Sign out unsubscribes the device
// from push first. A member has no tabs in it, only an admin's (the stage
// page, The stage): the brand opens the stage (/app/user/). With drawer, on a
// narrow screen, it has ☰ before the brand, carrying a dot while a row of the
// work tree in scope or a conversation of the rail's Me in scope needs the
// viewer. With stage, on a wide screen, the menu has Reset layout.
export function UserTitleBar({ boot, stage, drawer }: { boot: Bootstrap; stage?: StageBar; drawer?: DrawerToggle }) {
  const { channel } = useParams();
  const { data: scope } = useScope();
  const { data: rail } = useRail(channel);
  const theirs = scope ? boot.projects.filter((p) => inScope(scope, p)) : [];
  const workDot = useWorkNeedsYou(drawer ? theirs : []);
  const commsDot = !!rail && scoped(rail, scope).me.some((r) => r.needsYou && r.kind !== "work");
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
      <TitleBar brand={boot.brand} tabs={boot.tabs} mount={APP} home={APP} start={drawer && (
        <Tooltip label={drawer.opened ? "Hide the lists" : "Show the lists"}>
          <ActionIcon variant="subtle" color="gray" aria-label="Lists" aria-expanded={drawer.opened} onClick={drawer.toggle} style={{ position: "relative", overflow: "visible" }}>
            <MenuIcon size={20} />
            {(workDot || commsDot) && (
              <span role="img" aria-label="Needs you" title="Needs you"
                style={{ position: "absolute", top: 2, right: 2, width: 8, height: 8, borderRadius: 4, background: "var(--mantine-color-orange-6)" }} />
            )}
          </ActionIcon>
        </Tooltip>
      )} name={boot.user.name} initial={boot.user.initial} roles={boot.roles} manual={boot.manual} scope={<ScopePicker />} menu={
        <>
          <PushToggle push={push} />
          <Menu.Item onClick={soundsDialog.open}>Sounds…</Menu.Item>
          <Menu.Item onClick={appsDialog.open}>Connected apps…</Menu.Item>
          {stage && <Menu.Item onClick={stage.reset}>Reset layout</Menu.Item>}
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
