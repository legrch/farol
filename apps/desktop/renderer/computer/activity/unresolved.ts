import type { WindowSnapshot } from "../../contract/snapshot";
import type { UnresolvedAction } from "../../command/controls/row";
import { engineDown } from "../../../ipc/shell/runtime";
import { earlierClientClosed } from "../connection/earlier";
import { earlierClientRowCause, stopRowCause } from "../connection/unresolved";

/** The recorded operations whose outcome nobody confirmed. */
export function activityRows(snapshot: WindowSnapshot): UnresolvedAction[] {
  const down = engineDown(snapshot.engine);
  const rows: UnresolvedAction[] = [];
  for (const entry of snapshot.activity) {
    // Older builds recorded inconclusive pure page reads as uncertain effects.
    // Keep their original Activity records; there is no action to replay here.
    if (entry.kind === "chatgpt.observe-sign-in") continue;
    // An export's record says what became of a file, not of anything of Farol.
    if (entry.kind === "support.export") continue;
    // This exact legacy busy response refused opening a second browser. Keep
    // the Activity bytes; it is not an unfinished provider action.
    if (
      entry.kind === "chatgpt.open-browser" &&
      entry.outcome === "pending" &&
      entry.code === "CHATGPT_TASK_IN_PROGRESS" &&
      entry.lifecycle?.phase === "observed"
    )
      continue;
    if (entry.outcome !== "unknown" && entry.outcome !== "pending") continue;
    if (earlierClientClosed(entry, snapshot)) continue;
    // Old readers classified an observed running snapshot / cancellation ACK
    // as pending. Preserve those rows in Activity without treating a completed
    // observation as an unresolved effect. Actual UNKNOWN stays inspectable.
    if (
      entry.outcome === "pending" &&
      entry.code === null &&
      entry.lifecycle?.phase === "observed" &&
      (entry.kind === "computer_shell_read" ||
        entry.kind === "computer_shell_cancel")
    )
      continue;
    if (
      entry.outcome === "pending" &&
      entry.inFlight === true &&
      snapshot.status === "current" &&
      snapshot.runtime === "ready"
    )
      continue;
    rows.push({
      id: `operation:${entry.id}`,
      label: `${entry.source}: ${entry.label}`,
      state: entry.outcome,
      at: entry.at,
      inProgress:
        snapshot.status === "current" &&
        snapshot.runtime === "ready" &&
        entry.outcome === "pending" &&
        entry.inFlight === true,
      code: entry.code,
      cause:
        entry.code === "FRESH_SESSION_INTERRUPTED_COMMAND_UNKNOWN"
          ? "An earlier command was interrupted. Its outcome is unknown. New work is available; do not repeat the original command."
          : entry.inFlight === true && entry.outcome === "pending"
            ? "This action is still running. Wait for its result."
            : (earlierClientRowCause(snapshot, entry) ??
              (entry.kind === "connection.stop"
                ? stopRowCause(snapshot, entry, down)
                : "This is the recorded outcome of an earlier operation. Inspect its original result; do not submit it again.")),
    });
  }
  return rows;
}
