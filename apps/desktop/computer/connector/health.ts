import type { ConnectorHealthCheck, SecureMcpConnectorRuntime } from "./remote";
import { observeOperation } from "../../operations/observe";
import {
  bindingMatches,
  type ConnectorHealthCapture,
  type OwnerStoppedCapture,
} from "./capture";
import type { ConnectorSupervisorPorts } from "./ports";

/** The health capture with its currency predicate. */
export function connectorHealth(
  host: Pick<
    ConnectorSupervisorPorts,
    | "configuration"
    | "secureMcpConnectorRuntime"
    | "desktopGoCore"
    | "quitInProgress"
    | "buildId"
    | "connectorTaskAdmission"
    | "workspaceMutationAdmission"
    | "operationsStore"
  >,
) {
  // Passive diagnostics do not reserve the effect-admission lane or block UI.
  function captureConnectorHealth(): ConnectorHealthCapture | null {
    const owner = host.configuration(),
      connector = host.secureMcpConnectorRuntime(),
      core = host.desktopGoCore();
    const state = owner?.snapshot(),
      binding = core?.currentComputerConnectorBinding();
    if (
      !owner ||
      !connector ||
      !core?.backendAvailable ||
      !binding ||
      state?.status !== "ready" ||
      host.quitInProgress()
    )
      return null;
    const selected = state.settings.connectors.secureMcp,
      runtime = selected.runtime;
    if (
      !runtime ||
      state.assessment?.connectorUncertain !== false ||
      !connector.isRunning() ||
      connector.getTunnelObservation() !== null ||
      connector.hasUnresolvedEffect() ||
      runtime.buildId !== host.buildId ||
      binding.buildId !== host.buildId ||
      runtime.computerGeneration !== state.settings.computer.generation ||
      runtime.connectorGeneration !== selected.generation ||
      binding.connectorGeneration !== String(selected.generation)
    )
      return null;
    return {
      owner,
      connector,
      core,
      binding,
      runtimeGeneration: runtime.runtimeGeneration,
      computerGeneration: runtime.computerGeneration,
      connectorGeneration: runtime.connectorGeneration,
    };
  }

  function connectorHealthCurrent(original: ConnectorHealthCapture): boolean {
    const current = captureConnectorHealth();
    return (
      current !== null &&
      current.owner === original.owner &&
      current.connector === original.connector &&
      current.core === original.core &&
      current.runtimeGeneration === original.runtimeGeneration &&
      current.computerGeneration === original.computerGeneration &&
      current.connectorGeneration === original.connectorGeneration &&
      bindingMatches(original.binding, current.binding)
    );
  }

  // Go's newest observation says the owner closed the last session. Its
  // presentation holds only while nothing else of this desktop is under way;
  // it cannot restore a binding, start anything or replay a close.
  function captureOwnerStopped(): OwnerStoppedCapture | null {
    const owner = host.configuration(),
      connector = host.secureMcpConnectorRuntime(),
      core = host.desktopGoCore();
    const state = owner?.snapshot(),
      binding = core?.computerConnectorOwnerStoppedBinding();
    if (
      !owner ||
      !connector ||
      !core ||
      !binding ||
      state?.status !== "ready" ||
      host.quitInProgress() ||
      host.connectorTaskAdmission() ||
      host.workspaceMutationAdmission()
    )
      return null;
    const settings = state.settings,
      selected = settings.connectors.secureMcp;
    if (
      selected.runtime !== null ||
      state.assessment?.holds.ordinary !== false ||
      connector.isRunning() ||
      connector.hasUnresolvedEffect() ||
      connector.getTunnelObservation() !== null ||
      binding.buildId !== host.buildId ||
      binding.connectorGeneration !== String(selected.generation)
    )
      return null;
    return {
      owner,
      connector,
      core,
      binding,
      computerGeneration: settings.computer.generation,
      connectorGeneration: selected.generation,
    };
  }

  function ownerStoppedCurrent(original: OwnerStoppedCapture): boolean {
    const current = captureOwnerStopped();
    return (
      current !== null &&
      current.owner === original.owner &&
      current.connector === original.connector &&
      current.core === original.core &&
      current.binding === original.binding &&
      current.computerGeneration === original.computerGeneration &&
      current.connectorGeneration === original.connectorGeneration
    );
  }

  // The operations log is told how the check ended, not what it read.
  async function observedConnectorHealth(
    connector: Pick<SecureMcpConnectorRuntime, "check">,
    runtimeGeneration: string,
  ): Promise<ConnectorHealthCheck> {
    let found: ConnectorHealthCheck = { healthy: null };
    await observeOperation(
      host.operationsStore(),
      { source: "Setup", kind: "connection.health", target: {} },
      async () => {
        found = await connector.check(runtimeGeneration);
        return found.healthy;
      },
    );
    return found;
  }

  return {
    captureConnectorHealth,
    connectorHealthCurrent,
    captureOwnerStopped,
    ownerStoppedCurrent,
    observedConnectorHealth,
  };
}
export type ConnectorHealth = ReturnType<typeof connectorHealth>;
