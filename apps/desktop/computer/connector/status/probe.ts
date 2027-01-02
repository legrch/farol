import type { ConnectorSupervisorPorts } from "../host";
import type { ConnectorStatus } from "./view";

// The existing isolated-home proof is checked before this join starts.
// This native-test seam invokes only the same passive observer as the timer;
// it publishes no authority and is absent from ordinary owner launches.
export function connectorProbe(
  host: Pick<ConnectorSupervisorPorts, "powerMonitor">,
  status: Pick<
    ConnectorStatus,
    | "connectorConnection"
    | "captureConnectionStatus"
    | "connectionStatusCurrent"
    | "currentConnectionStatus"
  >,
) {
  const {
    connectorConnection,
    captureConnectionStatus,
    connectionStatusCurrent,
    currentConnectionStatus,
  } = status;

  process.addListener("farol-e2e-observe-connection", (reply: unknown) => {
    if (typeof reply !== "function") return;
    void (async () => {
      const original = captureConnectionStatus();
      if (!original) return { settled: false };
      let interrupted = false;
      const interrupt = () => {
        interrupted = true;
      };
      host.powerMonitor().on("suspend", interrupt);
      host.powerMonitor().on("resume", interrupt);
      try {
        // Settle any earlier read, then perform one after the test selected
        // its producer response. Coalescing cannot certify an older mode.
        await connectorConnection.sample();
        await connectorConnection.sample();
        return interrupted || !connectionStatusCurrent(original)
          ? { settled: false }
          : { settled: true, view: currentConnectionStatus() };
      } finally {
        host.powerMonitor().removeListener("suspend", interrupt);
        host.powerMonitor().removeListener("resume", interrupt);
      }
    })()
      .then(
        (value) => reply(value),
        () => reply({ settled: false }),
      )
      .catch(() => undefined);
  });
}
