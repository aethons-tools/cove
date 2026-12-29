import { Loader } from "@mantine/core";
import { lazy, Suspense } from "react";
import { useParams } from "react-router";
import { WorkPage } from "../work/WorkPage";

// The Work tab loads when it opens, out of the app's first load.
const Tab = lazy(() => import("../work/tree/WorkTab"));

export function Work() {
  const { key = "" } = useParams();
  return <WorkPage key={key} unitKey={key} />;
}

// WorkTab is the Work tab (/app/user/work and /app/user/work/:key;
// member-tabs.md, "The Work tab"): the work tree, the work item pane of the
// unit :key names, and its books pane.
export function WorkTab() {
  return (
    <Suspense fallback={<Loader m="md" size="sm" />}>
      <Tab />
    </Suspense>
  );
}
