import { Navigate, useLocation, useParams, type RouteObject } from "react-router";
import type { Bootstrap } from "./api/types";
import { Shell } from "./shell/Shell";
import { Home } from "./routes/Home";
import { Conversation } from "./routes/Conversation";
import { Session } from "./routes/Session";
import { WorkTab } from "./routes/Work";
import { NewMessage } from "./compose/NewMessage";
import { BoardPage } from "./boards/BoardPage";
import { Status } from "./routes/Status";
import { Books } from "./routes/Books";
import { NotFound } from "./routes/NotFound";
import { APP, workPath } from "./paths";

// routes are the app's client routes under /app/user/ (webapp serves
// index.html for every one of them).
export function routes(boot: Bootstrap): RouteObject[] {
  return [{
    path: APP,
    element: <Shell boot={boot} />,
    children: [
      { index: true, element: <Home /> },
      { path: "c/:channel", element: <Conversation /> },
      { path: "s/:session", element: <Session /> },
      { path: "work", element: <WorkTab /> },
      { path: "work/:key", element: <WorkTab /> },
      { path: "w/:key", element: <OldWork /> },
      { path: "new", element: <NewMessage /> },
      { path: "boards/:id", element: <BoardPage /> },
      { path: "p/:project", element: <Navigate to="status" replace /> },
      { path: "p/:project/status", element: <Status /> },
      { path: "p/:project/books", element: <Books /> },
      { path: "p/:project/books/:book/*", element: <Books /> },
      { path: "*", element: <NotFound /> },
    ],
  }];
}

// OldWork sends an old link to a unit's page, /app/user/w/<key>, to the
// stage's work tab with that unit open, its query and fragment kept (the
// architecture book's stage page, The address). The server redirects a page
// load (userui.workRedirect); this covers a link the app follows itself.
function OldWork() {
  const { key = "" } = useParams();
  const { search, hash } = useLocation();
  return <Navigate to={workPath(key) + search + hash} replace />;
}
