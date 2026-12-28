// The words of the problem card: what is wrong and the way to it.
import { NOT_CREATED } from "../../command/unavailable";
import type { WindowSnapshot } from "../../contract/snapshot";
import { stepEntry, type Facts } from "./facts";
import type { Problem, Step } from "./kinds";

// What a finished setup still names when something needs its owner.
const problemWords = {
  signin: {
    name: "sign-in",
    label: "Sign-in needs attention",
    button: "Review sign-in",
  },
  folders: {
    name: "workspace",
    label: "Workspace needs attention",
    button: "Review workspaces",
  },
  connection: {
    name: "connection",
    label: "Connection needs attention",
    button: "Review connection",
  },
  attachment: {
    name: "ChatGPT app",
    label: "ChatGPT app needs attention",
    button: "Review ChatGPT app",
  },
  state: {
    name: "connection",
    label: "Connection needs attention",
    button: "Refresh state",
  },
};
/** Said when the settings could not be read at all. */
export const evidence: Problem = {
  name: "evidence",
  label: undefined,
  title: "Setup evidence is unavailable",
  detail: "Review Setup before making changes to your saved configuration.",
  cause: undefined,
  button: "Review setup",
  action: "connection",
};
/** Said on a first run without an engine: nothing was saved to review. */
export const neverCreated: Problem = { ...evidence, detail: NOT_CREATED };

export function problemCard(
  { checklist, connection }: Facts,
  snapshot: WindowSnapshot,
  name: Step | "state",
): Problem {
  const words = problemWords[name];
  if (connection.notConnected)
    return {
      name,
      label: "Not connected",
      title: "Not connected",
      detail: "Your setup is saved. Farol will not connect by itself now.",
      cause: undefined,
      button: "Connect",
      action: "connect",
    };
  return {
    name,
    label: words.label,
    title: `${connection.connected ? "Connected" : "Setup complete"} · ${words.name} needs attention`,
    detail: connection.connected
      ? "The tunnel is live. "
      : "Your setup is saved. ",
    // The transport's own words, where the connection step still reads as
    // done.
    cause:
      name === "state"
        ? "Farol's current state has not been read, so nothing here is confirmed."
        : name === "connection" &&
            connection.transportNeedsAttention &&
            stepEntry(checklist, "connection")?.liveState === "verified"
          ? snapshot.connectionStatus?.detail
          : stepEntry(checklist, name)?.description.replace(
              "Completed during setup. ",
              "",
            ),
    button: words.button,
    action: name === "state" ? "refresh" : name,
  };
}
