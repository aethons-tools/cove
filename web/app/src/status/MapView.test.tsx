import { beforeEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import type { IsoMapProps } from "./IsoMap";
import { layoutDistricts } from "./iso";
import { jamMap } from "./model/fixture";
import { MapView } from "./MapView";

const can = vi.hoisted(() => ({ render3D: false }));
vi.mock("./model/webgl", () => ({ canRender3D: () => can.render3D }));

vi.mock("./model/ModelMap", () => ({
  default: function ModelMap(p: IsoMapProps & { onContextLost: () => void }) {
    return <div data-testid="model-map"><button type="button" onClick={p.onContextLost}>lose context</button></div>;
  },
}));

const props: IsoMapProps = {
  title: "Jam", districts: layoutDistricts(jamMap.districts), links: jamMap.links, tickets: [], outside: [],
  hidden: new Set(), selected: "", highlight: "", onDistrict: () => {}, onMarker: () => {}, onGround: () => {},
};

describe("MapView", () => {
  beforeEach(() => { can.render3D = false; });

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
});
