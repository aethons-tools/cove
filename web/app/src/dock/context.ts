import { createContext, useContext } from "react";
import type { DockviewApi } from "dockview-react";
import type { FloatKind, TabKind } from "./kinds";

// The stage's context (Stage.tsx provides it): what a part, a tab's menu,
// or a floating window uses to open things on the stage. It imports nothing
// of the stage at run time, so the areas' parts, which kinds.tsx imports,
// can use it.

export type How = "tab" | "peek";

export interface OpenOptions {
  // session is whether a conversation has a session (its peek's parts).
  session?: boolean;
  // left is how far from the stage's left edge a peek starts at least, so
  // it clears what's over that edge (the flyout).
  left?: number;
}

export interface StageValue {
  // open opens kind's param in a tab or the peek (open.ts has the rules).
  open(kind: TabKind, param: string, how?: How, opts?: OpenOptions): void;
  // closePeek closes the peek, if there is one.
  closePeek(): void;
  // float opens kind's floating window for param over the stage, or brings
  // it forward when it's open.
  float(kind: FloatKind, param: string): void;
  // resetLayout forgets the saved layouts and lays out the default.
  resetLayout(): void;
  api: DockviewApi | null;
}

export interface StageState extends StageValue {
  attach(api: DockviewApi): () => void;
}

export const StageContext = createContext<StageState | null>(null);

export function useStage(): StageValue {
  const s = useContext(StageContext);
  if (!s) throw new Error("useStage outside StageProvider");
  return s;
}
