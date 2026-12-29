import type { RailResponse, ScopeResponse } from "../api/types";

// The viewer's app scope: the projects, and Common, that the app shows them
// (metafore/books/architecture/usage/jam/app-scope.md). Common is what
// belongs to no project: a row's empty project.

// inScope reports whether a row of project is in scope; with no scope
// (not loaded yet, or refused) everything is.
export function inScope(scope: ScopeResponse | undefined, project: string): boolean {
  if (!scope) return true;
  return project === "" ? scope.common : !scope.hidden.includes(project);
}

// statusProject is the project the title bar's Map and Books tabs open: the first
// of the member's projects in scope, else their first; "" with none. The
// server picks the first load's the same way (appui.statusProject).
export function statusProject(projects: string[], scope: ScopeResponse | undefined): string {
  return projects.find((p) => inScope(scope, p)) ?? projects[0] ?? "";
}

// scopeLabel is the picker's label: All projects when nothing is cleared,
// otherwise the checked names, Common first.
export function scopeLabel(scope: ScopeResponse): string {
  const shown = scope.projects.filter((p) => !scope.hidden.includes(p));
  if (scope.common && shown.length === scope.projects.length) return "All projects";
  const names = scope.common ? ["Common", ...shown] : shown;
  return names.length > 0 ? names.join(", ") : "Nothing";
}

// scoped is rail with its Me, Work, and Agents rows limited to scope. The
// History and the counts (unreadTotal) stay whole.
export function scoped(rail: RailResponse, scope: ScopeResponse | undefined): RailResponse {
  if (!scope) return rail;
  return {
    ...rail,
    me: rail.me.filter((r) => inScope(scope, r.project)),
    work: rail.work.filter((w) => inScope(scope, w.project)),
    agents: rail.agents.filter((a) => inScope(scope, a.project)),
  };
}

// needsOutside is the projects ("" = Common) of the rail's rows out of
// scope that need the viewer: the picker's dots.
export function needsOutside(rail: RailResponse | undefined, scope: ScopeResponse | undefined): Set<string> {
  const out = new Set<string>();
  for (const r of rail?.me ?? []) {
    if (r.needsYou && !inScope(scope, r.project)) out.add(r.project);
  }
  return out;
}

// openScopePicker opens the scope picker, in the Jam app's title bar or at
// the top of VS Code's rail (the rail's "Nothing in your scope" link).
export const OPEN_SCOPE_PICKER = "jam-scope-picker";
export function openScopePicker(): void {
  window.dispatchEvent(new CustomEvent(OPEN_SCOPE_PICKER));
}
