import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { useEffect } from "react";
import type { StatusTicket } from "../api/types";
import userEvent from "@testing-library/user-event";
import type { IsoMapProps } from "./IsoMap";
import { layoutDistricts } from "./iso";
import { jamMap } from "./model/fixture";
import { MapView } from "./MapView";

const can = vi.hoisted(() => ({ render3D: false, mounts: 0, tickets: [] as unknown[] }));
vi.mock("./model/webgl", () => ({ canRender3D: () => can.render3D }));

vi.mock("./model/ModelMap", () => ({
  default: function ModelMap(p: IsoMapProps & { onContextLost: () => void }) {
    useEffect(() => { can.mounts++; }, []);
    can.tickets = p.tickets;
    return <div data-testid="model-map"><button type="button" onClick={p.onContextLost}>lose context</button></div>;
  },
}));

const props: IsoMapProps = {
  title: "Jam", districts: layoutDistricts(jamMap.districts), links: jamMap.links, tickets: [], outside: [],
  hidden: new Set(), selected: "", highlight: "", onDistrict: () => {}, onMarker: () => {}, onGround: () => {},
};

describe("MapView", () => {
  beforeEach(() => { can.render3D = false; can.mounts = 0; });

  it("draws the SVG map when the browser can't render 3D", () => {
    render(<MapView {...props} />);
    expect(screen.getByRole("group", { name: "Jam map" }).tagName).toBe("svg");
    expect(screen.queryByTestId("model-map")).toBeNull();
  });

  it("loads the 3D map when it can", async () => {
    can.render3D = true;
    render(<MapView {...props} />);
    expect(await screen.findByTestId("model-map")).toBeInTheDocument();
  });

  it("falls back to the SVG map when the WebGL context is lost", async () => {
    can.render3D = true;
    render(<MapView {...props} />);
    await userEvent.click(await screen.findByRole("button", { name: "lose context" }));
    expect(screen.queryByTestId("model-map")).toBeNull();
    expect(screen.getByRole("group", { name: "Jam map" }).tagName).toBe("svg");
  });

  it("keeps the 3D map, and so its zoom and selection, through a refetch", async () => {
    can.render3D = true;
    const { rerender } = render(<MapView {...props} />);
    await screen.findByTestId("model-map");
    const tickets = [{ identifier: "COV-1", status: "progress", district: "intercom" } as StatusTicket];
    rerender(<MapView {...props} tickets={tickets} />);
    expect(can.mounts).toBe(1);
    expect(can.tickets).toBe(tickets);
  });
});
