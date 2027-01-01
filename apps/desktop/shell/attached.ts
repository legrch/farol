import type { ConnectionStatusView } from "../ipc/computer/status";
import type { ConnectionStatusCapture } from "../computer/connector/capture";
import type { ProductConfigurationService } from "../settings/product";

// Whether the menu bar may show the connector as attached: only while a recent
// transport is live, the captured connection is still current, and settings
// show a current runtime and a confirmed app with no pending Computer edit, no
// unknown Computer outcome and no uncertain connector runtime.

export type MenuBarAttachedPorts = Readonly<{
  captureConnectionStatus: () => ConnectionStatusCapture | null;
  connectionStatusCurrent: (capture: ConnectionStatusCapture) => boolean;
  configuration: () => Pick<ProductConfigurationService, "snapshot"> | null;
  workspaceMutationOccupied: () => boolean;
}>;

export function menuBarAttached(
  ports: MenuBarAttachedPorts,
): (state: ConnectionStatusView["state"]) => boolean {
  return (state) => {
    const capture = ports.captureConnectionStatus();
    const snapshot = ports.configuration()?.snapshot();
    const assessment =
      snapshot?.status === "ready" ? snapshot.assessment : undefined;
    return (
      state === "recent_transport" &&
      capture?.kind === "running" &&
      ports.connectionStatusCurrent(capture) &&
      snapshot?.status === "ready" &&
      !ports.workspaceMutationOccupied() &&
      assessment !== undefined &&
      !assessment.connectorUncertain &&
      snapshot.settings.computer.pendingEdit === null &&
      !snapshot.settings.setup.computer.outcomeUnknown &&
      assessment.runtimeCurrent &&
      assessment.confirmed
    );
  };
}
