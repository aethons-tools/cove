import { Loader } from "@mantine/core";
import { lazy, Suspense } from "react";
import type { PartProps } from "../dock/kinds";

// The work tab's parts of a stage tab (the architecture book's stage page,
// Tab kinds), in StageParts.tsx: a chunk of their own, loaded as a part
// first draws. StageParts uses the stage, whose kinds import these, so
// importing it here would be a cycle.
const parts = () => import("./StageParts");
const Item = lazy(() => parts().then((m) => ({ default: m.ItemPart })));
const Books = lazy(() => parts().then((m) => ({ default: m.BooksPart })));
const Log = lazy(() => parts().then((m) => ({ default: m.LogPart })));
const Details = lazy(() => parts().then((m) => ({ default: m.WorkDetailsPart })));
const Spec = lazy(() => parts().then((m) => ({ default: m.WorkSpecPart })));

export function ItemPart(props: PartProps) {
  return <Suspense fallback={<Loader m="md" size="sm" />}><Item {...props} /></Suspense>;
}

export function BooksPart(props: PartProps) {
  return <Suspense fallback={<Loader m="md" size="sm" />}><Books {...props} /></Suspense>;
}

export function LogPart(props: PartProps) {
  return <Suspense fallback={<Loader m="md" size="sm" />}><Log {...props} /></Suspense>;
}

export function WorkDetailsPart(props: PartProps) {
  return <Suspense fallback={<Loader m="md" size="sm" />}><Details {...props} /></Suspense>;
}

export function WorkSpecPart(props: PartProps) {
  return <Suspense fallback={<Loader m="md" size="sm" />}><Spec {...props} /></Suspense>;
}
