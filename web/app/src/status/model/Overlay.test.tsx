import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import type { StatusBlocker, StatusTicket } from "../../api/types";
import type { Marker } from "../IsoMap";
import type { Status } from "../statuses";
import { jamMap } from "./fixture";
import { Overlay } from "./Overlay";

const ticket = (identifier: string, status: string): Marker =>
  ({ kind: "ticket", t: { identifier, title: `Title of ${identifier}`, status } as StatusTicket });
const blocker: Marker = { kind: "blocker", b: { identifier: "AET-66", title: "Update the pages" } as StatusBlocker };

const props = (over: Partial<Parameters<typeof Overlay>[0]> = {}): Parameters<typeof Overlay>[0] => ({
  districts: jamMap.districts,
  pins: [{ marker: ticket("COV-1", "progress"), district: "intercom" }, { marker: ticket("COV-2", "plan"), district: "intercom" }, { marker: blocker, district: "hub" }],
  at: new Map([["intercom", [120, 80]], ["pin:COV-1", [130, 90]], ["pin:COV-2", [140, 90]], ["pin:AET-66", [10, 10]]]),
  hidden: new Set<Status>(), selected: "", highlight: "", onDistrict: () => {}, onMarker: () => {},
  ...over,
});

describe("Overlay", () => {
  it("gives each district and pin a labelled button where the camera puts it", () => {
    render(<Overlay {...props()} />);
    const pin = screen.getByRole("button", { name: "COV-1 Title of COV-1" });
    expect(pin.closest("[data-district]")).toHaveAttribute("data-district", "intercom");
    expect(pin.style.transform).toBe("translate(130px, 90px)");
    const district = screen.getByRole("button", { name: "Intercom & sessions" });
    expect(district.style.transform).toBe("translate(120px, 80px)");
    expect(screen.getByRole("button", { name: "AET-66 Update the pages (blocker)" })).toBeInTheDocument();
  });

  it("leaves out what the camera hasn't placed", () => {
    render(<Overlay {...props({ at: new Map() })} />);
    expect(screen.queryAllByRole("button")).toHaveLength(0);
  });

  it("hides the pins of hidden statuses", () => {
    render(<Overlay {...props({ hidden: new Set<Status>(["plan"]) })} />);
    expect(screen.queryByRole("button", { name: "COV-2 Title of COV-2" })).toBeNull();
    expect(screen.getByRole("button", { name: "COV-1 Title of COV-1" })).toBeInTheDocument();
  });

  it("activates with a click, Enter and Space", () => {
    const onMarker = vi.fn(), onDistrict = vi.fn();
    render(<Overlay {...props({ onMarker, onDistrict })} />);
    fireEvent.keyDown(screen.getByRole("button", { name: "COV-1 Title of COV-1" }), { key: "Enter" });
    fireEvent.keyDown(screen.getByRole("button", { name: "Intercom & sessions" }), { key: " " });
    fireEvent.click(screen.getByRole("button", { name: "COV-2 Title of COV-2" }));
    expect(onMarker).toHaveBeenCalledTimes(2);
    expect(onMarker.mock.calls[0]![0].t.identifier).toBe("COV-1");
    expect(onDistrict).toHaveBeenCalledTimes(1);
    expect(onDistrict.mock.calls[0]![0].id).toBe("intercom");
  });

  it("gives each of 60 crowded pins its own button", () => {
    const pins = Array.from({ length: 60 }, (_, i) => ({ marker: ticket(`COV-${i}`, "ready"), district: "intercom" }));
    const at = new Map<string, [number, number]>(pins.map((p, i) => [`pin:COV-${i}`, [i, i]]));
    render(<Overlay {...props({ pins, at })} />);
    const names = screen.getAllByRole("button").map((b) => b.getAttribute("aria-label"));
    expect(names).toHaveLength(60);
    expect(new Set(names).size).toBe(60);
  });

  it("marks the highlighted pin and the selected district", () => {
    render(<Overlay {...props({ highlight: "COV-1", selected: "intercom" })} />);
    expect(screen.getByRole("button", { name: "COV-1 Title of COV-1" })).toHaveClass("hl");
    expect(document.querySelector("[data-district=intercom]")).toHaveClass("sel");
  });
});
