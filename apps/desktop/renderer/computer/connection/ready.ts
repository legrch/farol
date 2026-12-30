import { liveRuntime } from "../../../ipc/computer/live";
import { savedSignIn } from "../../../ipc/computer/readiness";
import { connectorConfirmed } from "../../../ipc/configuration/selected";
import type { WindowSnapshot } from "../../contract/snapshot";
import { dependencyFences } from "../../command/admission/fences";
import { connectionRefused, windowSteps } from "../../checkpoint/completion";
import { savedSettings } from "../../checkpoint/model";

/** Read-only presentation of existing authority and receipts; never a grant. */
export function computerSetup(snapshot: WindowSnapshot) {
  const settings = savedSettings(snapshot);
  const { current, running, checks } = windowSteps(snapshot);
  const buildId = snapshot.buildId ?? "";
  const runtimeCurrent =
    current &&
    snapshot.configuration?.status === "ready" &&
    liveRuntime(snapshot.configuration, buildId, running);
  const { pending, unknown } = dependencyFences(snapshot, "computer");
  // The engine checks every saved folder. An empty catalogue needs no access.
  const folderCurrent =
    settings?.computer.workspaces.length === 0 || checks.folders;
  const localConnectionCurrent =
    checks.connection &&
    !pending &&
    !unknown &&
    !settings?.computer.pendingEdit;
  // Confirmation survives a stopped runtime and does not require an app label.
  const confirmed =
    current && settings !== null && connectorConfirmed(settings);
  return {
    runtimeCurrent,
    ready:
      localConnectionCurrent &&
      folderCurrent &&
      confirmed &&
      !connectionRefused(snapshot),
    localConnectionCurrent,
    externalAccessVerified: confirmed,
    embeddedReady:
      current && settings !== null && savedSignIn(settings, buildId),
  };
}
