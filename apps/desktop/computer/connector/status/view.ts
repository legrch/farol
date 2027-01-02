import { channels } from "../../../ipc/channels";
import { ConnectionStatusTracker } from "./status";
import {
  unavailableConnectionStatus,
  type ConnectionStatusView,
} from "../../../ipc/computer/status";
import type { ConnectionStatusCapture } from "../capture";
import type { ConnectorSupervisorPorts } from "../host";
import { statusBody } from "./projection";
import type { ConnectorHealth } from "./health";

/** The passive connection status: its capture, tracker and projection. */
export function connectorStatus(
  host: Pick<
    ConnectorSupervisorPorts,
    "desktopGoCore" | "connectorTaskAdmission" | "window"
  >,
  health: Pick<
    ConnectorHealth,
    | "captureConnectorHealth"
    | "connectorHealthCurrent"
    | "captureOwnerStopped"
    | "ownerStoppedCurrent"
  >,
) {
  const {
    captureConnectorHealth,
    connectorHealthCurrent,
    captureOwnerStopped,
    ownerStoppedCurrent,
  } = health;
  let connectionStatusRevision = 0;
  let connectionStatusBody = "";
  let retainedConnectionView: ConnectionStatusView =
    unavailableConnectionStatus;

  // A command of this window holds its admission; a start Go runs by itself
  // says so.
  function connectionAdmissionInProgress(): boolean {
    const core = host.desktopGoCore();
    return (
      host.connectorTaskAdmission() ||
      (core?.backendAvailable === true &&
        core.connection.seen?.starting === true)
    );
  }

  const connectorConnection =
    new ConnectionStatusTracker<ConnectionStatusCapture>({
      capture: captureConnectionStatus,
      current: connectionStatusCurrent,
      observe: async (capture) => {
        if (capture.kind === "owner-stopped") {
          const { core, binding } = capture.original;
          const result =
            await core.observeComputerConnectorOwnerStoppedHealth(binding);
          return connectionStatusCurrent(capture) ? result : null;
        }
        const original = capture.original;
        const health = await original.connector.observeHealth();
        if (
          !health ||
          health.runtimeGeneration !== original.runtimeGeneration ||
          !connectorHealthCurrent(original)
        )
          return null;
        const result = await original.core.observeComputerConnectorHealth(
          health.expectedInstanceId,
          health.snapshot,
        );
        return connectorHealthCurrent(original) ? result : null;
      },
      now: Date.now,
      monotonic: () => performance.now(),
    });

  function captureConnectionStatus(): ConnectionStatusCapture | null {
    if (connectionAdmissionInProgress()) return null;
    const running = captureConnectorHealth();
    if (running) return { kind: "running", original: running };
    const stopped = captureOwnerStopped();
    return stopped ? { kind: "owner-stopped", original: stopped } : null;
  }

  function connectionStatusCurrent(capture: ConnectionStatusCapture): boolean {
    if (connectionAdmissionInProgress()) return false;
    return capture.kind === "running"
      ? connectorHealthCurrent(capture.original)
      : ownerStoppedCurrent(capture.original);
  }

  function currentConnectionStatus(): ConnectionStatusView {
    const value = connectorConnection.view();
    const body = statusBody(value);
    if (body !== connectionStatusBody) {
      connectionStatusBody = body;
      retainedConnectionView = Object.freeze({
        ...value,
        revision: ++connectionStatusRevision,
      });
      const window = host.window();
      if (window && !window.isDestroyed()) {
        try {
          window.webContents.send(
            channels.connectionStatus,
            retainedConnectionView,
          );
        } catch {
          /* A projection cannot change original lifecycle or admission. */
        }
      }
    }
    return retainedConnectionView;
  }

  return {
    connectionAdmissionInProgress,
    connectorConnection,
    captureConnectionStatus,
    connectionStatusCurrent,
    currentConnectionStatus,
  };
}
export type ConnectorStatus = ReturnType<typeof connectorStatus>;
