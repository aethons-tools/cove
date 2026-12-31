import type { Bootstrap } from "./api/types";
import { ADMIN } from "./paths";

const tab = (key: string, label: string, href: string) => ({ key, label, href, badge: 0, badgeRed: false, badgeTitle: "" });

// adminBoot is a loopback admin's bootstrap (no user: the brand opens nothing).
export const adminBoot: Bootstrap = {
  brand: "Acme Jam", name: "local admin", initial: "L", roles: "admin", member: false, signOut: false, manual: false,
  tabs: [tab("dashboard", "Dashboard", ADMIN), tab("config", "Config", ADMIN + "config/tracking"), tab("agents", "Agents", ADMIN + "agents"), tab("health", "Health", ADMIN + "health")],
};

// memberBoot is an admin who is a project member too: their app scope limits
// the Agents list and the Config tree's projects.
export const memberBoot: Bootstrap = { ...adminBoot, name: "Ada", initial: "A", roles: "member · admin", member: true };
