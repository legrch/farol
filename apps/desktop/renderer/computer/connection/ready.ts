import { onboardingFacts } from "../../../ipc/computer/onboarding";
import { savedSignIn } from "../../../ipc/computer/readiness";
import type { WindowSnapshot } from "../../contract/snapshot";
import { dependencyFences } from "../../command/admission/fences";

/** Read-only presentation of existing authority and receipts; never a grant. */
export function computerSetup(snapshot: WindowSnapshot) {
  const configuration =
    snapshot.configuration?.status === "ready" ? snapshot.configuration : null;
  const settings = configuration?.settings ?? null;
  const steps = configuration?.steps;
  const buildId = snapshot.buildId ?? "";
  // A runtime saved as ready is what Farol wants to restore. It is a connection
  // only while this core observes it running.
  const running = snapshot.connectionRuntime === "running";
  const saved = onboardingFacts(settings, buildId);
  const runtimeCurrent = saved.runtimeCurrent && running;
  const { pending, unknown } = dependencyFences(snapshot, "computer");
  const current =
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    settings !== null &&
    buildId !== "";
  const admissible =
    current && !pending && !unknown && !settings?.computer.pendingEdit;
  // The engine checks every saved folder. An empty catalogue needs no access.
  const folderCurrent =
    settings?.computer.workspaces.length === 0 || steps?.folders === true;
  const localConnectionCurrent =
    admissible && running && steps?.connection === true;
  // Confirmation survives a stopped runtime and does not require an app label.
  const confirmed = current && saved.confirmed;
  return {
    runtimeCurrent,
    ready: localConnectionCurrent && folderCurrent && confirmed,
    localConnectionCurrent,
    externalAccessVerified: confirmed,
    embeddedReady: current && savedSignIn(settings, buildId),
  };
}
