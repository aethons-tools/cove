// Jam's own map as of 2026-12-23 (metafore/map.yml), for the status map's tests
// and its dev preview (web/app/dev/model-map.tsx).
import type { StatusDistrict } from "../../api/types";

const d = (id: string, name: string, at: [number, number], size: [number, number], height: number, outside = false): StatusDistrict =>
  ({ id, name, at, size, height, outside, teams: [], pages: [] });

export const jamMap: { title: string; districts: StatusDistrict[]; links: string[][] } = {
  title: "Jam",
  districts: [
    d("intercom", "Intercom & sessions", [0, 0], [4, 3], 1.2),
    d("dispatch", "Requisitioner", [4.4, 0], [3, 3], 1.2),
    d("app", "App & VS Code", [4, 3.4], [3.4, 3], 1),
    d("studios", "Studios & kits", [8, 0], [3.6, 6.4], 1.6),
    d("books", "Books & metafore", [0, 7], [7.4, 4], 0.9),
    d("hub", "Signal hub", [8, 7], [3.6, 4], 1),
    d("config", "Serve & config", [0, 3.4], [3.6, 3], 1),
    d("linear", "Linear", [-4.6, 0], [3.4, 3], 0.35, true),
    d("github", "GitHub", [-4.6, 3.4], [3.4, 3], 0.35, true),
    d("process", "Process (jam-config)", [-4.6, 7], [3.4, 4], 0.35, true),
    d("anthropic", "Anthropic", [12.6, 0], [3, 3], 0.35, true),
  ],
  links: [["linear", "dispatch"], ["github", "studios"], ["github", "hub"], ["anthropic", "studios"],
    ["process", "config"], ["dispatch", "studios"], ["intercom", "studios"], ["hub", "intercom"]],
};
