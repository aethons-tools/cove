// The app's icons: Tabler's outline icons (MIT), stroke 1.5, in the text's
// color. This is the one file that imports @tabler/icons-react (ESLint
// enforces it), so an icon changes here and the bundle holds only these.
// Each is named by what it means; the table is the Jam app page's Icons.
import {
  IconBook, IconBooks, IconCheck, IconChevronDown, IconChevronRight, IconListCheck, IconMap, IconMenu2,
  IconMessage, IconMessages, IconMoon, IconPictureInPictureOff, IconPictureInPictureOn, IconPin,
  IconPinned, IconSquareCheck, IconSun, IconSunMoon, IconTerminal2, IconX,
  type Icon as TablerIcon, type IconProps as TablerIconProps,
} from "@tabler/icons-react";

// IconProps: size defaults to the text's height (1em); an icon alone on a
// button passes size={20}.
export type IconProps = Omit<TablerIconProps, "stroke" | "color">;

function icon(T: TablerIcon) {
  return function Icon({ size = "1em", ...rest }: IconProps) {
    return <T size={size} stroke={1.5} aria-hidden {...rest} />;
  };
}

// Kinds and lists (the stage page's Icons).
export const MapIcon = icon(IconMap);
export const BookIcon = icon(IconBook);
export const BooksIcon = icon(IconBooks);
export const WorkItemIcon = icon(IconSquareCheck);
export const WorkIcon = icon(IconListCheck);
export const ConversationIcon = icon(IconMessage);
export const ConversationsIcon = icon(IconMessages);
export const SessionIcon = icon(IconTerminal2);

// Buttons.
export const MenuIcon = icon(IconMenu2);
export const ThemeAutoIcon = icon(IconSunMoon);
export const ThemeLightIcon = icon(IconSun);
export const ThemeDarkIcon = icon(IconMoon);
export const CheckIcon = icon(IconCheck);
export const PinIcon = icon(IconPin);
export const PinnedIcon = icon(IconPinned);
export const FloatIcon = icon(IconPictureInPictureOn);
export const DockIcon = icon(IconPictureInPictureOff);
export const CloseIcon = icon(IconX);
export const FoldedIcon = icon(IconChevronRight);
export const UnfoldedIcon = icon(IconChevronDown);
export const DropdownIcon = UnfoldedIcon;
