import { describe, expect, it } from "vitest";
import { render } from "@testing-library/react";
import { CloseIcon, SessionIcon } from "./icons";

describe("icons", () => {
  it("draws an outline at stroke 1.5, the text's height and color", () => {
    const { container } = render(<SessionIcon />);
    const svg = container.querySelector("svg")!;
    expect(svg).toHaveAttribute("stroke-width", "1.5");
    expect(svg).toHaveAttribute("width", "1em");
    expect(svg).toHaveAttribute("height", "1em");
    expect(svg).toHaveAttribute("stroke", "currentColor");
    expect(svg).toHaveAttribute("fill", "none");
    expect(svg).toHaveAttribute("aria-hidden", "true");
  });

  it("takes a size for an icon alone on a button", () => {
    const { container } = render(<CloseIcon size={20} />);
    const svg = container.querySelector("svg")!;
    expect(svg).toHaveAttribute("width", "20");
    expect(svg).toHaveAttribute("stroke-width", "1.5");
  });
});
