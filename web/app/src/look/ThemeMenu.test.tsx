import { afterEach, describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { MantineProvider } from "@mantine/core";
import { theme } from "../theme";
import { ACCENT_KEY } from "./accent";
import { ThemeMenu } from "./ThemeMenu";

// checked is whether a menu item carries IconCheck.
const checked = (el: HTMLElement) => !!el.querySelector(".tabler-icon-check");

const mount = () => render(<MantineProvider theme={theme} defaultColorScheme="auto" env="test"><ThemeMenu /></MantineProvider>);

describe("the Theme menu", () => {
  afterEach(() => {
    localStorage.clear();
    delete document.documentElement.dataset.accent;
  });

  it("draws the Theme button as the scheme's icon, 20px", async () => {
    const user = userEvent.setup();
    mount();
    const button = screen.getByRole("button", { name: "Theme" });
    expect(button.querySelector("svg.tabler-icon-sun-moon")).toHaveAttribute("width", "20");
    await user.click(button);
    await user.click(await screen.findByRole("menuitem", { name: "Light" }));
    expect(button.querySelector("svg.tabler-icon-sun")).toHaveAttribute("width", "20");
    await user.click(screen.getByRole("menuitem", { name: "Dark" }));
    expect(button.querySelector("svg.tabler-icon-moon")).toHaveAttribute("width", "20");
  });

  it("picks a scheme and an accent at once, keeps itself open, and remembers both", async () => {
    const user = userEvent.setup();
    const { unmount } = mount();
    await user.click(screen.getByRole("button", { name: "Theme" }));
    expect(await screen.findByRole("menuitem", { name: "Auto" })).toSatisfy(checked);
    expect(screen.getByRole("menuitem", { name: "Jam magenta" })).toSatisfy(checked);
    expect(screen.getAllByRole("menuitem")).toHaveLength(10);
    expect(screen.getAllByRole("menuitem").filter(checked)).toHaveLength(2);
    // Each accent's swatch takes its accent's --accent from tokens.css.
    const swatch = screen.getByRole("menuitem", { name: "Petrol" }).querySelector("[data-accent]");
    expect(swatch).toHaveAttribute("data-accent", "petrol");
    expect(swatch?.getAttribute("style")).toContain("background: var(--accent)");

    await user.click(screen.getByRole("menuitem", { name: "Dark" }));
    expect(document.documentElement).toHaveAttribute("data-mantine-color-scheme", "dark");
    expect(screen.getByRole("menuitem", { name: "Dark" })).toSatisfy(checked);
    expect(screen.getByRole("menuitem", { name: "Auto" })).not.toSatisfy(checked);

    await user.click(screen.getByRole("menuitem", { name: "Petrol" }));
    expect(document.documentElement.dataset.accent).toBe("petrol");
    expect(localStorage.getItem(ACCENT_KEY)).toBe("petrol");
    expect(screen.getByRole("menuitem", { name: "Petrol" })).toSatisfy(checked);
    expect(screen.getByRole("menuitem", { name: "Jam magenta" })).not.toSatisfy(checked);

    // A reload: both come back as picked.
    unmount();
    mount();
    await user.click(screen.getByRole("button", { name: "Theme" }));
    expect(await screen.findByRole("menuitem", { name: "Dark" })).toSatisfy(checked);
    expect(screen.getByRole("menuitem", { name: "Petrol" })).toSatisfy(checked);
  });
});
