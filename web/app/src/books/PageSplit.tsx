import { isValidElement, useContext, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { Split } from "../panes/Split";
import { DetailsOut } from "./out";
import { PageDetails } from "./PagePanel";

// PageSplit is the open page over what shows under it, the page details or
// the spec panel, with a bar between them the person drags and Hide, which
// folds what is under the page away (member-tabs.md, "The shared panes"):
// the browser keeps both for the pane named split. With nothing under it,
// the page alone. In the dock, the page details are a panel of their own
// (member-tabs.md, Panels): the page shows alone, and its details go to the
// page-details panel while its books panel leads (DetailsOut).
export function PageSplit({ split, page, under, editing }: { split: string; page: ReactNode; under?: ReactNode; editing?: boolean }) {
  const out = useContext(DetailsOut);
  const cls = editing ? "books-page books-editing" : "books-page";
  if (out && isValidElement(under) && under.type === PageDetails) {
    return <div className={cls}>{page}{out.target && createPortal(under, out.target)}</div>;
  }
  if (!under) return <div className={cls}>{page}</div>;
  return (
    <div className={`${cls} books-split`}>
      <Split name={split} label="details" fold="second" initial={65} first={page} second={under} />
    </div>
  );
}
