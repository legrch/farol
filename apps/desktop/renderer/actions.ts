import { pendingStarts } from "./computer/connection/cancel";
import {
  anyStopUnconfirmed,
  STOP_UNCONFIRMED,
  unconfirmedStop,
} from "./command/stop";
import {
  earlierClientClosed,
  earlierClientSaid,
  earlierClientSentence,
} from "./computer/connection/earlier";
import { fencesNothing } from "./command/export";
import { toMakeAgain } from "./command/unconfirmed";
import type { Intent } from "./contract/intent";
import type { WindowSnapshot } from "./contract/snapshot";
import { savedCaveat } from "./computer/settings/held";
import { engineDown } from "../../../src/pkg/ipc/runtime";

export type UnresolvedAction = Readonly<{
  id: string;
  label: string;
  cause: string;
  state: "pending" | "unknown";
  at?: number;
  code?: string | null;
  inProgress?: boolean;
}>;
const unresolved = (intent: Intent) =>
  intent.state === "pending" ||
  intent.state === "unknown" ||
  intent.code === "SETTINGS_WRITE_FAILED";

/**
 * What the recorded row of an unconfirmed Stop says. Rows are kept for weeks,
 * so only the newest of the stops, starts and repairs still points at
 * Disconnect, only where the connection page offers it, and none does while the
 * engine that would stop is down.
 */
export function stopRowCause(
  snapshot: WindowSnapshot,
  row: Readonly<{ at: number }>,
  down = false,
): string {
  if (down) return "This Stop was not confirmed.";
  if (superseded(snapshot.activity, row))
    return "This earlier Stop was not confirmed. Check the current connection status.";
  if (
    snapshot.configuration?.status !== "ready" ||
    pendingStarts(snapshot).length > 0 ||
    anyStopUnconfirmed(snapshot) ||
    snapshot.configuration.settings.connectors.secureMcp.runtime !== null
  )
    return STOP_UNCONFIRMED;
  // A record that names no connector is not an observation that none runs.
  return snapshot.connectionStatus?.state === "stopped"
    ? "This Stop was not confirmed. Nothing is connected now."
    : "This Stop was not confirmed. Check the current connection status.";
}

const superseded = (
  activity: WindowSnapshot["activity"],
  row: Readonly<{ at: number }>,
) =>
  activity.some(
    (entry) =>
      entry.at > row.at &&
      /^connection\.(?:stop|start|repair)$/u.test(entry.kind),
  );

/**
 * What Go says now of an earlier connection's client, for the newest row of a
 * stop, start or repair that only waited for it; null for every other row.
 */
export function earlierClientRowCause(
  snapshot: WindowSnapshot,
  row: Readonly<{ at: number; kind: string; code: string | null }>,
): string | null {
  return engineDown(snapshot.engine) || superseded(snapshot.activity, row)
    ? null
    : earlierClientSentence(row.code, row.kind === "connection.stop", snapshot);
}

/** Current window receipts and saved unresolved operations; never invent a retry. */
export function unresolvedActions(
  snapshot: WindowSnapshot,
  retained: readonly Intent[] = [],
): readonly UnresolvedAction[] {
  const intents = new Map(
    Object.values(snapshot.intents).map((intent) => [intent.id, intent]),
  );
  retained.forEach((intent) => intents.set(intent.id, intent));
  // Nothing is offered to read or to press while the engine is down.
  const down = engineDown(snapshot.engine);
  const rows: UnresolvedAction[] = [...intents.values()]
    .filter(
      (intent) =>
        unresolved(intent) &&
        !intent.savedValueRead &&
        !fencesNothing(intent.id) &&
        !earlierClientClosed(intent, snapshot) &&
        !(
          intent.state === "pending" &&
          intent.inFlight === true &&
          snapshot.status === "current" &&
          snapshot.runtime === "ready"
        ),
    )
    .map((intent) => ({
      id: intent.id,
      label: intent.id.startsWith("settings:")
        ? intent.id.split(":")[1]!.replaceAll(".", " ").replaceAll("-", " ")
        : intent.id.replaceAll(":", " ").replaceAll("-", " "),
      state: intent.state === "pending" ? "pending" : "unknown",
      inProgress:
        snapshot.status === "current" &&
        snapshot.runtime === "ready" &&
        intent.state === "pending" &&
        intent.inFlight === true,
      cause:
        intent.state === "pending"
          ? "This action is still waiting for its result. Wait for it to finish."
          : (earlierClientSaid([intent], snapshot) ??
            (unconfirmedStop(intent)
              ? down
                ? "This Stop was not confirmed."
                : STOP_UNCONFIRMED
              : toMakeAgain(intent)
                ? savedCaveat(intent)!
                : "Farol could not confirm the result. The action may have taken effect; do not repeat it.")),
      code: intent.code,
    }));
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
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  if (settings) {
    for (const [step, value] of Object.entries(settings.setup)) {
      if (!("outcomeUnknown" in value && value.outcomeUnknown)) continue;
      // Farol checks the folder of an unknown file outcome itself.
      if (step === "computer") {
        const check =
          snapshot.configuration?.status === "ready"
            ? snapshot.configuration.folderCheck
            : undefined;
        const checking = check === "checking" || check === "waiting";
        rows.push({
          id: "setup:computer",
          label: "Workspace access",
          state: checking ? "pending" : "unknown",
          cause: checking
            ? "Farol is checking folder access."
            : check === "stop-unconfirmed"
              ? "The connection stop is not confirmed, so folder access is not checked."
              : "Workspace access has not passed its check.",
        });
      } else
        rows.push({
          id: `setup:${step}`,
          label: step === "chatgpt" ? "ChatGPT sign-in" : "Connection check",
          state: "unknown",
          cause: down
            ? "The saved setup check has no confirmed outcome."
            : "The saved setup check has no confirmed outcome. Refresh status to inspect available evidence; this does not repeat the check.",
        });
    }
    if (settings.connectors.secureMcp.runtime?.state === "outcome_unknown")
      rows.push({
        id: "connection-runtime",
        label: "Local connection",
        state: "unknown",
        cause: down
          ? "The connection operation has no confirmed result."
          : "The connection operation has no confirmed result. Refresh status before taking another action.",
      });
  }
  for (const operationId of new Set(
    [
      settings?.computer.pendingEdit?.operationId,
      snapshot.workspaceEditDelivery,
    ].filter((id): id is string => Boolean(id)),
  ))
    rows.push({
      id: `workspace-edit:${operationId}`,
      label: "Workspace edit",
      state: "pending",
      cause:
        snapshot.workspaceEditDelivery === operationId
          ? "The existing edit result is waiting for delivery acknowledgement. Review it before preparing another edit."
          : down
            ? "An existing workspace edit has no confirmed result."
            : "An existing workspace edit is waiting for observation. Read its result without submitting another edit.",
    });
  const update = snapshot.update;
  if (update.phase === "failed" && update.recoveryRequired)
    rows.push({
      id: "update-recovery",
      label: "Update recovery",
      state: "unknown",
      cause:
        "An earlier update has no confirmed completion. Inspect the existing recovery options before taking another update action.",
      code: update.code,
    });
  else if (
    update.phase === "checking" ||
    update.phase === "downloading" ||
    update.phase === "applying"
  )
    rows.push({
      id: "update-progress",
      label: "Update in progress",
      state: "pending",
      cause:
        "The current update action is still in progress. Wait for its result; do not start it again.",
    });
  for (const [id, preference] of [
    ["automatic-update", update.automaticUpdatePreference],
    ["install-on-quit", update.installOnQuitPreference],
  ] as const)
    if (preference?.status === "unknown")
      rows.push({
        id,
        label: "Update preference",
        state: "unknown",
        cause: down
          ? "The saved update preference could not be confirmed."
          : "The saved update preference could not be confirmed. Refresh status before changing it again.",
        code: preference.code,
      });
  return rows;
}

// What a refused row calls the action the owner asked for.
export const actionNames: Readonly<Record<string, string>> = {
  "chatgpt.open-browser": "Opening ChatGPT",
  "chatgpt.open-sign-in": "Opening sign-in",
  "chatgpt.present-browser": "Opening ChatGPT",
  "chatgpt.verify": "Checking sign-in",
  "computer.add-workspace": "Adding a workspace",
  "computer.check-folder": "Checking a workspace",
  "computer.keep-settings": "Using the saved settings",
  "computer.remove-workspace": "Removing a workspace",
  "computer.rename": "Renaming a workspace",
  "computer.update-access": "Changing workspace access",
  "computer.update-commands": "Changing allowed commands",
  "computer.update-file-policy": "Changing file rules",
  "computer.update-git-history": "Changing Git history access",
  "computer.verify-workspace": "Checking a workspace",
  "connector.check-attachment": "Checking the ChatGPT app",
  "connector.check-health": "Checking the connection",
  "connector.discover-client": "Finding the connection helper",
  "connector.repair": "Repairing the connection",
  "connector.save-and-connect": "Saving and connecting",
  "connector.select-chatgpt-app": "Choosing the ChatGPT app",
  "connector.start": "Connecting",
  "connector.stop": "Disconnecting",
  "connector.verify-app": "Checking the ChatGPT app",
  "connector.verify-separate-app": "Checking the ChatGPT app",
  "support.export": "Exporting the support file",
};
const attachmentKinds = [
  "connector.verify-app",
  "connector.verify-separate-app",
  "connector.check-attachment",
  "connector.select-chatgpt-app",
];
// The Setup step that holds the control a refused action is made with.
export function stepOf(kind: string) {
  if (attachmentKinds.includes(kind)) return "attachment";
  if (kind.startsWith("computer.")) return "folders";
  if (kind.startsWith("connector.")) return "connection";
  if (kind === "chatgpt.verify" || kind === "chatgpt.open-sign-in")
    return "signin";
  return undefined;
}
