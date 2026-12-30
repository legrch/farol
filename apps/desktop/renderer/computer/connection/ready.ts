import { onboardingFacts } from "../../../ipc/computer/onboarding";
import { savedSignIn } from "../../../ipc/computer/readiness";
import { connectorConfirmed } from "../../../ipc/configuration/selected";
import { connectorRuntimeUncertain } from "../../../ipc/configuration/uncertainty";
import type { WindowSnapshot } from "../../contract/snapshot";
import { dependencyFences } from "../../command/admission/fences";
import { connectionRefused, windowSteps } from "../../checkpoint/completion";
import { savedSettings } from "../../checkpoint/model";

/** Read-only presentation of existing authority and receipts; never a grant. */
export function computerSetup(snapshot: WindowSnapshot) {
  const settings = savedSettings(snapshot);
  const { current, running, checks } = windowSteps(snapshot);
  const buildId = snapshot.buildId ?? "";
  // Go withholds all steps during an edit or uncertain connector change.
  // Only the tunnel light still needs the saved runtime in that case.
  const runtimeCurrent =
    checks.connection ||
    (current &&
      running &&
      settings !== null &&
      (settings.computer.pendingEdit !== null ||
        connectorRuntimeUncertain(settings)) &&
      onboardingFacts(settings, buildId).runtimeCurrent);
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
