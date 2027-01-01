import { afterEach, describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { theme } from "../theme";
import { ACCENT_KEY } from "./accent";
import { ThemeMenu } from "./ThemeMenu";

// checked is whether a menu item is picked: aria-checked, and IconCheck.
const checked = (el: HTMLElement) => {
  const on = el.getAttribute("aria-checked") === "true";
  if (on !== !!el.querySelector(".tabler-icon-check")) throw new Error(`${el.textContent}: aria-checked and the check disagree`);
  return on;
};

const mount = () => render(<MantineProvider theme={theme} defaultColorScheme="auto" env="test"><ThemeMenu /></MantineProvider>);

describe("the Theme menu", () => {
  afterEach(() => {
    localStorage.clear();
    delete document.documentElement.dataset.accent;
  });

  it("draws the Theme button as the scheme's icon, 20px, and names the scheme", async () => {
    const user = userEvent.setup();
    mount();
    const button = screen.getByRole("button", { name: "Theme (auto)" });
    expect(button.querySelector("svg.tabler-icon-sun-moon")).toHaveAttribute("width", "20");
    await user.click(button);
    await user.click(await screen.findByRole("menuitemradio", { name: "Light" }));
    expect(button.querySelector("svg.tabler-icon-sun")).toHaveAttribute("width", "20");
    expect(button).toHaveAccessibleName("Theme (light)");
    await user.click(screen.getByRole("menuitemradio", { name: "Dark" }));
    expect(button.querySelector("svg.tabler-icon-moon")).toHaveAttribute("width", "20");
    expect(button).toHaveAccessibleName("Theme (dark)");
  });

  it("picks a scheme and an accent at once, keeps itself open, and remembers both", async () => {
    const user = userEvent.setup();
    const { unmount } = mount();
    await user.click(screen.getByRole("button", { name: "Theme (auto)" }));
    expect(await screen.findByRole("menuitemradio", { name: "Auto" })).toSatisfy(checked);
    expect(screen.getByRole("menuitemradio", { name: "Jam magenta" })).toSatisfy(checked);
    expect(screen.getAllByRole("menuitemradio")).toHaveLength(10);
    expect(screen.getAllByRole("menuitemradio").filter(checked)).toHaveLength(2);
    // Each accent's swatch takes its accent's --accent from tokens.css.
    const swatch = screen.getByRole("menuitemradio", { name: "Petrol" }).querySelector("[data-accent]");
    expect(swatch).toHaveAttribute("data-accent", "petrol");
    expect(swatch?.getAttribute("style")).toContain("background: var(--accent)");

    await user.click(screen.getByRole("menuitemradio", { name: "Dark" }));
    expect(document.documentElement).toHaveAttribute("data-mantine-color-scheme", "dark");
    expect(screen.getByRole("menuitemradio", { name: "Dark" })).toSatisfy(checked);
    expect(screen.getByRole("menuitemradio", { name: "Auto" })).not.toSatisfy(checked);

    await user.click(screen.getByRole("menuitemradio", { name: "Petrol" }));
    expect(document.documentElement.dataset.accent).toBe("petrol");
    expect(localStorage.getItem(ACCENT_KEY)).toBe("petrol");
    expect(screen.getByRole("menuitemradio", { name: "Petrol" })).toSatisfy(checked);
    expect(screen.getByRole("menuitemradio", { name: "Jam magenta" })).not.toSatisfy(checked);

    // A reload: both come back as picked.
    unmount();
    mount();
    await user.click(screen.getByRole("button", { name: "Theme (dark)" }));
    expect(await screen.findByRole("menuitemradio", { name: "Dark" })).toSatisfy(checked);
    expect(screen.getByRole("menuitemradio", { name: "Petrol" })).toSatisfy(checked);
  });
});
