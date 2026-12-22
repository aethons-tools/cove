import { useIsMutating } from "@tanstack/react-query";
import { useEffect, useRef } from "react";
import { useNavigate, useParams } from "react-router";
import { useBoot } from "../BootContext";
import { APP } from "../paths";
import { inScope } from "../scope/scope";
import { SAVE_SCOPE, useScope } from "../scope/useScope";
import { StatusPage } from "../status/StatusPage";

// Status is a project's status view (/app/user/p/<project>/status). When a
// scope change hides its project, it goes to the first of the member's
// projects in scope, replacing the page; with none, it stays. It waits for
// the scope's save to settle, so a refused save, which puts the scope back,
// leaves the page where it is. A link to a project already out of scope
// still opens it (metafore/books/architecture/usage/jam/app-scope.md).
export function Status() {
  const { project = "" } = useParams();
  const boot = useBoot();
  const { data: scope } = useScope();
  const saving = useIsMutating({ mutationKey: SAVE_SCOPE }) > 0;
  const navigate = useNavigate();
  // shown is whether the scope last seen showed this page's project.
  const shown = useRef<{ project: string; in: boolean } | null>(null);
  useEffect(() => {
    if (!scope || saving) return;
    const now = inScope(scope, project);
    const was = shown.current?.project === project && shown.current.in;
    shown.current = { project, in: now };
    if (!was || now) return;
    const next = boot.projects.find((p) => inScope(scope, p));
    if (next) navigate(`${APP}p/${encodeURIComponent(next)}/status`, { replace: true });
  }, [scope, saving, project, boot.projects, navigate]);
  return <StatusPage key={project} project={project} />;
}
