import type { ConnectionStatusView } from "../ipc/computer/status";
import type { ConnectionStatusCapture } from "../connector/capture";
import { connectorRuntimeUncertain } from "../ipc/configuration/uncertainty";
import { liveRuntime } from "../ipc/computer/live";
import { onboardingFacts } from "../ipc/computer/onboarding";
import type { ProductConfigurationService } from "../configuration/product";

// Whether the menu bar may show the connector as attached: only while a recent
// transport is live, the captured connection is still current, and settings
// show a current runtime and a confirmed app with no pending Computer edit, no
// unknown Computer outcome and no uncertain connector runtime.

export type MenuBarAttachedPorts = Readonly<{
  captureConnectionStatus: () => ConnectionStatusCapture | null;
  connectionStatusCurrent: (capture: ConnectionStatusCapture) => boolean;
  configuration: () => Pick<ProductConfigurationService, "snapshot"> | null;
  workspaceMutationOccupied: () => boolean;
  buildId: string;
}>;

export function menuBarAttached(
  ports: MenuBarAttachedPorts,
): (state: ConnectionStatusView["state"]) => boolean {
  return (state) => {
    const capture = ports.captureConnectionStatus();
    const snapshot = ports.configuration()?.snapshot();
    const facts =
      snapshot?.status === "ready"
        ? onboardingFacts(snapshot.settings, ports.buildId)
        : null;
    return (
      state === "recent_transport" &&
      capture?.kind === "running" &&
      ports.connectionStatusCurrent(capture) &&
      snapshot?.status === "ready" &&
      !ports.workspaceMutationOccupied() &&
      !connectorRuntimeUncertain(snapshot.settings) &&
      snapshot.settings.computer.pendingEdit === null &&
      !snapshot.settings.setup.computer.outcomeUnknown &&
      // The capture above is of a running connector.
      liveRuntime(snapshot, ports.buildId, true) &&
      facts?.runtimeCurrent === true &&
      facts.confirmed
    );
  };
}
