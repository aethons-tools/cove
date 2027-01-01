import type { ReactNode } from "react";
import { Split } from "../panes/Split";

// PageSplit is the open page over what shows under it, the page details or
// the spec panel, with a bar between them the person drags and Hide, which
// folds what is under the page away (the architecture book's stage page, "The
// shared panes"): the browser keeps both for the pane named split. With
// nothing under it, the page alone.
export function PageSplit({ split, page, under, editing }: { split: string; page: ReactNode; under?: ReactNode; editing?: boolean }) {
  const cls = editing ? "books-page books-editing" : "books-page";
  if (!under) return <div className={cls}>{page}</div>;
  return (
    <div className={`${cls} books-split`}>
      <Split name={split} label="details" fold="second" initial={65} first={page} second={under} />
    </div>
  );
}
