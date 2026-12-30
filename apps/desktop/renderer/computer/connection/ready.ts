import { onboardingFacts } from "../../../ipc/computer/onboarding";
import { connectorConfirmed } from "../../../ipc/configuration/selected";
import { routeReadiness } from "../../../ipc/computer/readiness";
import type { WindowSnapshot } from "../../contract/snapshot";
import { signInPresentation } from "../../chat/session/presentation";
import { dependencyFences } from "../../command/admission/fences";
import { folderCheck, onlyFileMark } from "../folder/mark";

/** Read-only presentation of existing authority and receipts; never a grant. */
export function computerSetup(snapshot: WindowSnapshot) {
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  const buildId = snapshot.buildId ?? "";
  // A runtime saved as ready is what Farol wants to restore. It is a connection
  // only while this core observes it running.
  const running = snapshot.connectionRuntime === "running";
  const saved = onboardingFacts(settings, buildId);
  const facts = {
    ...saved,
    runtimeCurrent: saved.runtimeCurrent && running,
  };
  const connector = settings?.connectors.secureMcp;
  const runtime = connector?.runtime;
  const verified = settings?.setup.computer.verified;
  // Never substitute the first saved grant for the verified workspace.
  const workspace =
    settings?.computer.workspaces.find(
      (item) => item.workspaceId === verified?.workspaceId,
    ) ?? null;
  const { pending, unknown } = dependencyFences(snapshot, "computer");
  const current =
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    settings !== null &&
    buildId !== "";
  const admissible =
    current && !pending && !unknown && !settings?.computer.pendingEdit;
  const fileAccessCurrent =
    facts.folder === "ready" &&
    workspace !== null &&
    verified?.buildId === buildId &&
    verified.configRevision === settings?.computer.generation;
  const configured =
    facts.client && facts.credentialStored && facts.tunnelId !== null;
  const folderCurrent = !facts.hasFolder || fileAccessCurrent;
  const runtimeIdentityCurrent =
    runtime != null &&
    runtime.buildId === buildId &&
    runtime.computerGeneration === settings?.computer.generation &&
    runtime.connectorGeneration === connector?.generation;
  // What ChatGPT itself showed; it stands over restarts and folder changes.
  const confirmed =
    current && settings !== null && connectorConfirmed(settings);
  const ready =
    admissible && folderCurrent && facts.runtimeCurrent && confirmed;
  const embedded =
    settings && current
      ? routeReadiness(settings.setup.chatgpt, {
          stale: settings.setup.chatgpt.verified?.buildId !== buildId,
        })
      : "not-configured";
  return {
    facts,
    ready,
    workspacesVerified: admissible && fileAccessCurrent,
    localConnectionCurrent:
      admissible && runtimeIdentityCurrent && facts.runtimeCurrent,
    externalAccessVerified: confirmed,
    embeddedChatGPT: signInPresentation(snapshot).label,
    // The saved readiness of the embedded page, which a test needs.
    embeddedReady: embedded === "ready",
    label: onlyFileMark(snapshot)
      ? folderCheck(snapshot) === "checking"
        ? "Connection check pending"
        : folderCheck(snapshot) === "stop-unconfirmed"
          ? "Outcome unknown"
          : "Setup needed"
      : unknown
        ? "Outcome unknown"
        : pending
          ? "Connection check pending"
          : !current
            ? "Connection check needed"
            : ready
              ? "Computer ready"
              : !folderCurrent || !configured
                ? "Setup needed"
                : "Connection check needed",
    canStart:
      admissible && folderCurrent && configured && connector?.runtime === null,
    canReconnect:
      admissible &&
      folderCurrent &&
      configured &&
      runtimeIdentityCurrent &&
      (runtime?.state === "ready" || runtime?.state === "unreachable"),
    next: unknown
      ? "Inspect the existing outcome. Do not repeat an unknown action."
      : pending
        ? "Wait for the pending action before changing the connection."
        : !current
          ? "Refresh the current state before changing the connection."
          : settings?.computer.pendingEdit
            ? "Observe the existing folder edit before changing the connection."
            : !folderCurrent
              ? "Approve a folder, choose optional write and command access, then verify the workspace."
              : !configured
                ? "Choose the tunnel client and save the tunnel connection."
                : !facts.runtimeCurrent
                  ? "Start a stopped connection, or explicitly reconnect a current runtime."
                  : !ready
                    ? "Add your app in ChatGPT, then send one test message."
                    : facts.hasFolder
                      ? "Current folder, connection and app checks passed."
                      : "Connection verified. No workspace access is enabled.",
  };
}
