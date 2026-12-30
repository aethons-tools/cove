import { createContext } from "react";

// Seen says whether a conversation is on screen: false for one in a dock
// panel behind another tab, or under a page that hides the dock. A
// conversation that isn't seen neither marks itself read nor claims the
// device's push focus.
export const Seen = createContext(true);
