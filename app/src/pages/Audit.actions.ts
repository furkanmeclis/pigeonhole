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
  "transcribe.run",
  "get_transcript",
  "transcribe",
  "extension.update",
  "extension.model_download",
  "extension.test",
  "settings.privacy",
  "settings.alerts",
  "keyword.alert",
  "fetch_history",
  "fetch_history.result",
  "settings.quiet",
  "agent.expiry",
  "agent.expire",
  "agent.projects",
  "settings.report",
  "queue.add",
  "queue.sent",
  "queue.cancel",
  "queue.expire",
  "queue.fail",
  "client.connect",
  "client.disconnect",
] as const;

/** Rows about a transcript (the extension's runs and the agent tools that read or request one). */
export function isTranscriptAction(action: string): boolean {
  return action === "transcribe.run" || action === "get_transcript" || action === "transcribe";
}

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
    case "queued":
      return "info";
    default:
      return "neutral";
  }
}
