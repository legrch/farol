import { drainComputerConnector } from "./drain";
import type { SecureMcpConnectorRuntime } from "./remote";
import type { DesktopGoCore } from "../core/host";
import { observeOperation } from "../operations/observe";
import type { OperationsStore } from "../operations/store";

// Stopping the one Secure MCP connector and confirming that it stopped: the
// hold on the launch root that start and stop share, and the ordered stop path that
// drains an in-flight start, stops the connector and the Go owner, then confirms
// the lifecycle. Main keeps every owner; each `let`
// there is a late getter here, so the optional arguments default to the live
// owners at the moment of the call, never at the moment this is built. Nothing
// here retries a stop or reinterprets a
// failure: an unconfirmed stop is thrown, never acknowledged.

// The calls the stop path makes on the hold. It has more, which consumers
// outside this path still call.
export type StopLifecycle = Readonly<{
  untouched: () => boolean;
  beginStop: () => Promise<void>;
  waitForStop: () => Promise<void>;
  confirmStop: () => Promise<void>;
}>;

export type ConnectorStopPorts<L extends StopLifecycle> = Readonly<{
  secureMcpConnectorRuntime: () => SecureMcpConnectorRuntime | null;
  desktopGoCore: () => DesktopGoCore | null;
  operationsStore: () => OperationsStore;
  createLifecycle: () => L;
}>;

export function createConnectorStop<L extends StopLifecycle>(
  ports: ConnectorStopPorts<L>,
) {
  const {
    secureMcpConnectorRuntime,
    desktopGoCore,
    operationsStore,
    createLifecycle,
  } = ports;

  let desktopComputerMcpLifecycle: L | null = null;
  function computerMcpLifecycle(): L {
    // Boot owns one lifecycle so concurrent Start/Stop share stop admission.
    desktopComputerMcpLifecycle ??= createLifecycle();
    return desktopComputerMcpLifecycle;
  }

  async function stopAndConfirmComputerMcp(
    connector = secureMcpConnectorRuntime(),
    inFlightStart: Promise<void> | null = null,
    core = desktopGoCore(),
    reason?: "owner_stop",
    originalStopParent?: string,
    quitStartDeadlineAt?: number,
  ): Promise<void> {
    if (!connector) throw new Error("CONNECTOR_STOP_UNCONFIRMED");
    // Ordinary Stop is forbidden while C7 owns an unresolved original. Only
    // the already-admitted original parent may execute its single native effect.
    if (core && originalStopParent === undefined) {
      const custody = await core.observeOriginalStop();
      if (custody.restricted) throw new Error("CONNECTOR_STOP_UNCONFIRMED");
    }
    if (
      core?.independentSession &&
      inFlightStart === null &&
      !connector.isRunning()
    ) {
      if (originalStopParent !== undefined)
        throw new Error("CONNECTOR_STOP_UNCONFIRMED");
      // This run never owned the retained legacy tunnel. Close only its current
      // native connector port; old lifecycle markers remain history.
      await core.closeComputerConnector(reason);
      return;
    }
    const lifecycle = computerMcpLifecycle();
    // No core ever started and no connector runs: nothing of this run is there
    // to stop, so a Quit ends cleanly. Nothing is confirmed by leaving, and the
    // owner's Stop, which carries a reason, is still asked and fails.
    if (
      !core &&
      reason === undefined &&
      originalStopParent === undefined &&
      inFlightStart === null &&
      !connector.isRunning() &&
      lifecycle.untouched()
    )
      return;
    await observeOperation(
      operationsStore(),
      { source: "You", kind: "connection.stop", target: {} },
      () =>
        connector.observeStopAttempt(() =>
          drainComputerConnector({
            beginStop: () => lifecycle.beginStop(),
            startInFlight: inFlightStart,
            startDeadlineAt: quitStartDeadlineAt,
            waitForMcpStop: () => lifecycle.waitForStop(),
            stopConnector: () => connector.stop(),
            withdrawOwner: async () => {
              // A failure remains unconfirmed; it cannot authorize a new launch.
              if (
                quitStartDeadlineAt !== undefined &&
                Date.now() >= quitStartDeadlineAt
              )
                throw new Error("CONNECTOR_STOP_UNCONFIRMED");
              await core?.closeComputerConnector(reason, originalStopParent);
            },
            confirmStop: () => lifecycle.confirmStop(),
          }),
        ),
    );
  }

  return { computerMcpLifecycle, stopAndConfirmComputerMcp };
}
