// trackerName is the tracker an issue URL is on, for a ticket card's link.
export function trackerName(url: string): string {
  try {
    const host = new URL(url).hostname;
    if (host.endsWith("linear.app")) return "Linear";
    if (host.endsWith("github.com")) return "GitHub";
    return host;
  } catch {
    return "Tracker";
  }
}
