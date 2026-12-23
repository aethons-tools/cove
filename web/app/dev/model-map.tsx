// The 3D status map's dev preview: ModelMap full screen on Jam's map
// (src/status/model/fixture.ts) with tickets of every status, and 60 on
// one district, for tuning its look by eye; ?svg draws SvgMap instead.
import { StrictMode, useState } from "react";
import { createRoot } from "react-dom/client";
import type { StatusBlocker, StatusTicket } from "../src/api/types";
import { layoutDistricts } from "../src/status/iso";
import { jamMap } from "../src/status/model/fixture";
import ModelMap from "../src/status/model/ModelMap";
import SvgMap from "../src/status/model/SvgMap";
import { MORNING } from "../src/status/statuses";
import "../src/status/status.css";

const districts = layoutDistricts(jamMap.districts);
const own = jamMap.districts.filter((d) => !d.outside && d.id !== "intercom");
let n = 0;
const ticket = (district: string, status: string): StatusTicket => ({
  identifier: `COV-${++n}`, title: `A ${status} ticket`, url: "", state: "", status, district, pages: [], labels: [], waitsOn: [], blockers: [],
});
const tickets = [
  ...own.flatMap((d, i) => MORNING.slice(i % 3).flatMap((st, j) => Array.from({ length: 1 + ((i + j) % 2) }, () => ticket(d.id, st)))),
  ...Array.from({ length: 60 }, (_, i) => ticket("intercom", MORNING[Math.floor(i / 9) % MORNING.length]!)),
];
const outside: StatusBlocker[] = [{ identifier: "AET-66", title: "Update the pages", url: "", state: "Backlog", team: "AET", satisfied: false, district: "hub" }];

function Preview() {
  const q = new URLSearchParams(location.search);
  const [selected, setSelected] = useState(q.get("selected") ?? "");
  const [highlight, setHighlight] = useState(q.get("highlight") ?? "");
  const View = q.has("svg") ? SvgMap : ModelMap;
  return (
    <View title={jamMap.title} districts={districts} links={jamMap.links} tickets={tickets} outside={outside}
      hidden={new Set()} selected={selected} highlight={highlight}
      onDistrict={(d) => { setSelected(d.id); setHighlight(""); }}
      onMarker={(m) => setHighlight(m.kind === "ticket" ? m.t.identifier : m.b.identifier)}
      onGround={() => { setSelected(""); setHighlight(""); }}
      onContextLost={() => console.warn("WebGL context lost")} />
  );
}

createRoot(document.getElementById("root")!).render(<StrictMode><Preview /></StrictMode>);
