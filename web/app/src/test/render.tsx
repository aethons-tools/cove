import { render, screen, within } from "@testing-library/react";
import type { UserEvent } from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { Notifications } from "@mantine/notifications";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryRouter, RouterProvider } from "react-router";
import type { Bootstrap } from "../api/types";
import { theme } from "../theme";
import { routes } from "../App";

export const boot: Bootstrap = {
  brand: "Acme Jam", user: { id: "usr_1", name: "alice", initial: "A" }, roles: "member", admin: false, signOut: true, manual: false,
  tabs: [
    { key: "work", label: "Work", href: "/app/user/work", badge: 0, badgeRed: false, badgeTitle: "" },
    { key: "comms", label: "Comms", href: "/app/user/", badge: 0, badgeRed: false, badgeTitle: "" },
  ],
  attachMax: 0, pushKey: "", boards: false, pushFocus: false, newSession: false, projects: [],
};

export function renderApp(b: Bootstrap, path = "/app/user/", client = new QueryClient({ defaultOptions: { queries: { retry: false } } })) {
  const router = createMemoryRouter(routes(b), { initialEntries: [path] });
  return Object.assign(render(
    <MantineProvider theme={theme} env="test">
      <Notifications />
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    </MantineProvider>,
  ), { router });
}

// openRail opens a narrow screen's drawer (the default in jsdom, where no
// media query matches) at Conversations, its list at first: the rail.
export async function openRail(user: UserEvent) {
  await user.click(await screen.findByRole("button", { name: "Lists" }));
  const drawer = await screen.findByRole("dialog", { name: "Lists" });
  await within(drawer).findByRole("tab", { name: /^Conversations/, selected: true });
  return drawer;
}
