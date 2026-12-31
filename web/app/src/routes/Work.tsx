import { Loader } from "@mantine/core";
import { lazy, Suspense } from "react";

// The Work tab loads when it opens, out of the app's first load.
const Tab = lazy(() => import("../work/tree/WorkTab"));

// WorkTab is the Work tab (/app/user/work and /app/user/work/:key;
// the architecture book's stage page, "Narrow screens"): the work tree, the work item pane of the
// unit :key names, and its books pane.
export function WorkTab() {
  return (
    <Suspense fallback={<Loader m="md" size="sm" />}>
      <Tab />
    </Suspense>
  );
}
