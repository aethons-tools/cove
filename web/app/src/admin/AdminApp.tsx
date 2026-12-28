import { Navigate, type RouteObject } from "react-router";
import type { Bootstrap } from "./api/types";
import { AdminShell } from "./AdminShell";
import { NoSuchPage } from "./NoSuchPage";
import { ADMIN } from "./paths";
import { UsersPage } from "./users/UsersPage";
import { TrackingPage } from "./tracking/TrackingPage";
import { ProjectsPage } from "./projects/ProjectsPage";
import { ProjectPage } from "./projects/ProjectPage";
import { MembersPage } from "./projects/MembersPage";
import { MemberPage } from "./projects/MemberPage";
import { IntercomPage } from "./projects/IntercomPage";
import { EscalationPage } from "./projects/EscalationPage";
import { DispatchPage } from "./projects/DispatchPage";
import { BooksPage } from "./projects/BooksPage";
import { WorkPage } from "./projects/WorkPage";
import { AgentsPage } from "./roles/AgentsPage";
import { RolePage } from "./roles/RolePage";
import { DestinationsPage } from "./specs/DestinationsPage";
import { DestinationPage } from "./specs/DestinationPage";
import { CredentialsPage } from "./credentials/CredentialsPage";
import { ModelSpecsPage } from "./specs/ModelSpecsPage";
import { ModelSpecPage } from "./specs/ModelSpecPage";
import { AssistantSpecsPage } from "./assistants/AssistantSpecsPage";
import { AssistantSpecPage } from "./assistants/AssistantSpecPage";
import { KitsPage } from "./kits/KitsPage";
import { KitPage } from "./kits/KitPage";
import { AgentsPage as AgentsTab } from "./agents/AgentsPage";
import { AgentPage } from "./agents/AgentPage";
import { DashboardPage } from "./dash/DashboardPage";
import { ChannelLogPage } from "./health/ChannelLogPage";
import { HealthPage } from "./health/HealthPage";
import { SearchPage } from "./search/SearchPage";
import { TimelinePage } from "./agents/TimelinePage";
import { UserPage } from "./users/UserPage";

// adminRoutes are the admin area's client routes under ADMIN (webapp serves
// index.html for every one of them). An unknown path is NoSuchPage.
export function adminRoutes(boot: Bootstrap): RouteObject[] {
  return [{
    path: ADMIN,
    element: <AdminShell boot={boot} />,
    children: [
      { index: true, element: <DashboardPage /> },
      { path: "config", element: <Navigate to="tracking" replace /> },
      { path: "config/tracking", element: <TrackingPage /> },
      { path: "config/projects", element: <ProjectsPage /> },
      { path: "config/projects/:project", element: <ProjectPage /> },
      { path: "config/projects/:project/members", element: <MembersPage /> },
      { path: "config/projects/:project/members/:user", element: <MemberPage /> },
      { path: "config/projects/:project/intercom", element: <IntercomPage /> },
      { path: "config/projects/:project/escalation", element: <EscalationPage /> },
      { path: "config/projects/:project/dispatch", element: <DispatchPage /> },
      { path: "config/projects/:project/work", element: <WorkPage /> },
      { path: "config/projects/:project/books", element: <BooksPage /> },
      { path: "config/projects/:project/agents", element: <AgentsPage /> },
      { path: "config/projects/:project/agents/:role", element: <RolePage /> },
      { path: "config/destinations", element: <DestinationsPage /> },
      { path: "config/destinations/:name", element: <DestinationPage /> },
      { path: "config/credentials", element: <CredentialsPage /> },
      { path: "config/model-specs", element: <ModelSpecsPage /> },
      { path: "config/model-specs/:name", element: <ModelSpecPage /> },
      { path: "config/assistant-specs", element: <AssistantSpecsPage /> },
      { path: "config/assistant-specs/:name", element: <AssistantSpecPage /> },
      { path: "config/kits", element: <KitsPage /> },
      { path: "config/kits/:kit", element: <KitPage /> },
      { path: "config/users", element: <UsersPage /> },
      { path: "config/users/:user", element: <UserPage /> },
      { path: "agents", element: <AgentsTab /> },
      { path: "agents/:id", element: <AgentPage /> },
      { path: "agents/:id/session", element: <TimelinePage /> },
      { path: "health", element: <HealthPage /> },
      { path: "health/intercom", element: <ChannelLogPage /> },
      { path: "search", element: <SearchPage /> },
      { path: "*", element: <NoSuchPage /> },
    ],
  }];
}
