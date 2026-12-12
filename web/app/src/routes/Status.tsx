import { useParams } from "react-router";
import { StatusPage } from "../status/StatusPage";

// Status is a project's status view (/app/user/p/<project>/status).
export function Status() {
  const { project = "" } = useParams();
  return <StatusPage key={project} project={project} />;
}
