// The words of each card but the problem's, from the facts Home read.
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { commandAllowed } from "../../command/admission/allowed";
import {
  checkedTime,
  previousAppCheck,
} from "../../computer/connection/checked";
import { changeHeld, heldSaid } from "../../computer/settings/held";
import type { Facts } from "./facts";
import type { Held, Progress, Status, Step, Steps } from "./kinds";

const stepLabels: Readonly<Record<Step, string>> = {
  signin: "Sign in to ChatGPT",
  folders: "Choose workspaces",
  connection: "Connect this Mac",
  attachment: "Add Farol to ChatGPT and test it",
};
/** What holds a saved change, when something does. */
export function heldCard(
  snapshot: WindowSnapshot,
  local: readonly Intent[],
  result: string,
): Held | null {
  const said = heldSaid(snapshot);
  if (!said) return null;
  const notSaved = changeHeld(snapshot);
  return {
    title: notSaved ? "Check your last change" : "Restart Farol",
    said,
    result: notSaved ? result : "",
    keep: notSaved
      ? {
          disabled: !commandAllowed(
            snapshot,
            "computer.keep-settings",
            undefined,
            local,
          ),
        }
      : null,
  };
}

export function progressCard(
  {
    computer,
    connection,
    appChecking,
    restoring,
    updating,
    checkingFolders,
  }: Facts,
  snapshot: WindowSnapshot,
  {
    checking,
    connectionPending,
  }: { checking: boolean; connectionPending: boolean },
): Progress {
  const [title, detail] = updating
    ? ["Restarting to update…", "Your saved setup stays in place."]
    : restoring
      ? ["Starting Farol…", "Loading your saved setup and connection."]
      : connection.restoring
        ? [
            "Connecting again…",
            "Farol is restoring your saved connection by itself. Your saved setup stays in place.",
          ]
        : appChecking
          ? [
              "Checking ChatGPT connection…",
              "Waiting for ChatGPT to confirm it can reach this Mac.",
            ]
          : [
              connectionPending && !computer.localConnectionCurrent
                ? "Connecting to this Mac…"
                : checkingFolders &&
                    !checking &&
                    snapshot.connectionChecking !== true
                  ? "Checking workspaces…"
                  : "Checking connection…",
              checkingFolders
                ? "Farol is checking folder access. Your saved setup stays in place."
                : "Checking the local connection. Your saved setup stays in place.",
            ];
  return {
    title: title!,
    detail: detail!,
    slowDetail: updating
      ? "The update is still being installed. Your setup remains saved."
      : "The current check is still in progress. Your setup remains saved.",
    action: appChecking ? "view" : checking ? "checking" : null,
    waits: connection.restoring && !updating && !restoring,
  };
}

export function stepsCard({ checklist, first }: Facts): Steps {
  return {
    entries: checklist.entries.map((entry, index) => ({
      step: entry.step,
      label: stepLabels[entry.step],
      state:
        entry.state === "verified"
          ? "done"
          : entry === first
            ? "current"
            : "pending",
      current: entry === first,
      mark: entry.state === "verified" ? "✓" : index + 1,
      note:
        entry.state === "verified"
          ? "Done"
          : entry === first
            ? entry.state === "pending"
              ? "In progress"
              : entry.state === "unknown"
                ? "Result unconfirmed"
                : "Next step"
            : "Pending",
    })),
    next: first?.step ?? "attachment",
  };
}

export function statusCard(
  { computer, connection }: Facts,
  snapshot: WindowSnapshot,
  local: readonly Intent[],
  checking: boolean,
): Status {
  const count =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings.computer.workspaces.length
      : 0;
  const previous =
    connection.connected && computer.externalAccessVerified
      ? null
      : previousAppCheck(snapshot);
  return {
    mark: checking
      ? "…"
      : connection.connected || connection.savedSetupReady
        ? "✓"
        : "!",
    attention: connection.attention,
    title: checking
      ? "Checking connection…"
      : connection.transportNeedsAttention
        ? "Connection needs attention"
        : connection.connected
          ? "Connected"
          : connection.unconfirmedSavedSetup
            ? "Connection not confirmed"
            : connection.savedSetupReady
              ? "Setup complete"
              : "ChatGPT connection needs a check",
    text: checking
      ? { said: "Waiting for the current connection check." }
      : connection.transportNeedsAttention
        ? { said: snapshot.connectionStatus?.detail }
        : {
            summary:
              connection.connected && computer.externalAccessVerified
                ? "ChatGPT can reach this Mac"
                : connection.connected && connection.savedSetupReady
                  ? "Your ChatGPT setup is saved"
                  : connection.connected
                    ? "The tunnel is live"
                    : connection.savedSetupReady
                      ? "Your ChatGPT setup is saved"
                      : "Connection available · Check the ChatGPT app connection",
            workspaces: count,
            noun: count === 1 ? "workspace" : "workspaces",
          },
    checked: checkedTime(snapshot),
    verification: previous && {
      name: previous.currentSettings
        ? "Last ChatGPT verification"
        : "Earlier ChatGPT verification (previous settings)",
      when: previous.when,
    },
    check:
      !connection.transportNeedsAttention &&
      !connection.unconfirmedSavedSetup &&
      (connection.connected || connection.savedSetupReady)
        ? {
            disabled:
              snapshot.update.phase === "applying" ||
              !commandAllowed(
                snapshot,
                "connector.check-health",
                undefined,
                local,
              ),
          }
        : null,
    review: connection.transportNeedsAttention
      ? { label: "Review connection", step: "connection" }
      : connection.connected || connection.savedSetupReady || checking
        ? null
        : { label: "Review ChatGPT connection", step: "attachment" },
  };
}
