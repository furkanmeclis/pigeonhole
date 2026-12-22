/** Audit actions the sidecar writes (tools and control API). */
export const ACTIONS = [
  "hello",
  "list_projects",
  "open_monitor",
  "wait_for_messages",
  "close_monitor",
  "get_history",
  "get_media",
  "send_attempt",
  "send_message",
  "send_reaction",
  "send_media",
  "mark_read",
  "auth",
  "connect",
  "logout",
  "risk_ack",
  "kill_switch",
  "project.create",
  "project.archive",
  "project.unarchive",
  "member.add",
  "member.remove",
  "agent.create",
  "agent.revoke",
  "connect.request",
  "connect.approve",
  "connect.deny",
  "connect.expire",
  "oauth.register",
  "oauth.token",
  "oauth.refresh",
  "settings.update",
] as const;

/** Badge colour of an audit result. `attempt` rows record a send that was tried, not sent. */
export function resultVariant(r: string): "success" | "error" | "warning" | "neutral" | "info" {
  switch (r) {
    case "ok":
      return "success";
    case "denied":
      return "warning";
    case "error":
    case "reuse": // a used refresh token came back: the connection was cut off
      return "error";
    case "attempt":
      return "info";
    default:
      return "neutral";
  }
}
