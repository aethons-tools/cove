import { ActionIcon, Menu, Tooltip, useMantineColorScheme, type MantineColorScheme } from "@mantine/core";
import { useEffect, useState, type ComponentProps } from "react";
import { CheckIcon, ThemeAutoIcon, ThemeDarkIcon, ThemeLightIcon } from "../icons";
import { ACCENTS, saveAccent, savedAccent, watchAccent } from "./accent";

const SCHEMES: { id: MantineColorScheme; name: string }[] = [
  { id: "auto", name: "Auto" },
  { id: "light", name: "Light" },
  { id: "dark", name: "Dark" },
];

// Radio is a menu item's button as a radio: Menu.Item forces role="menuitem"
// on what it renders, and this puts menuitemradio back (aria-checked says
// which is picked).
function Radio(props: ComponentProps<"button">) {
  return <button type="button" {...props} role="menuitemradio" />;
}

// ThemeMenu is the title bar's Theme button: its menu picks the color scheme
// (kept where Mantine saves it) and the accent (accent.ts). A pick applies at
// once and the menu stays open, so accents can be compared.
export function ThemeMenu() {
  const { colorScheme, setColorScheme } = useMantineColorScheme();
  const [accent, setAccent] = useState(savedAccent);
  // Another tab's pick moves the check too.
  useEffect(() => watchAccent(setAccent), []);
  const check = (on: boolean) => on ? <CheckIcon /> : null;
  return (
    <Menu position="bottom-end" closeOnItemClick={false}>
      <Menu.Target>
        <Tooltip label="Theme">
          <ActionIcon variant="subtle" aria-label={`Theme (${colorScheme})`}>
            {colorScheme === "dark" ? <ThemeDarkIcon size={20} /> : colorScheme === "light" ? <ThemeLightIcon size={20} /> : <ThemeAutoIcon size={20} />}
          </ActionIcon>
        </Tooltip>
      </Menu.Target>
      <Menu.Dropdown>
        <div role="group" aria-label="Scheme">
          <Menu.Label>Scheme</Menu.Label>
          {SCHEMES.map((s) => (
            <Menu.Item key={s.id} component={Radio} aria-checked={colorScheme === s.id}
              rightSection={check(colorScheme === s.id)} onClick={() => setColorScheme(s.id)}>
              {s.name}
            </Menu.Item>
          ))}
        </div>
        <Menu.Divider />
        <div role="group" aria-label="Accent">
          <Menu.Label>Accent</Menu.Label>
          {ACCENTS.map((a) => (
            <Menu.Item key={a.id} component={Radio} aria-checked={accent === a.id}
              leftSection={<span aria-hidden data-accent={a.id} style={{ display: "inline-block", width: 14, height: 14, borderRadius: 7, background: "var(--accent)" }} />}
              rightSection={check(accent === a.id)}
              onClick={() => { saveAccent(a.id); setAccent(a.id); }}>
              {a.name}
            </Menu.Item>
          ))}
        </div>
      </Menu.Dropdown>
    </Menu>
  );
}
