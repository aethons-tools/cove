import { createContext } from "react";
import type { RenderContext } from "../render";
import type { Request } from "../render/model";
import type { Refused } from "./session";

// EditorContext is what the page editor's blocks need from the Books view:
// how to draw a locked block as the view draws it, the open requests
// (parsed) to mark another request's change in one, this request's id, Write
// after, and this page's refusal.
export type EditorContextValue = {
  render: RenderContext;
  requests: Map<string, Request>;
  titles: Map<string, string>;
  self: string;
  writeAfter: (req: string) => void;
  busy: boolean;
  refused?: Refused;
};

export const EditorContext = createContext<EditorContextValue | null>(null);
