import type { BrowserWindow, PowerMonitor } from "electron";
import type { ChatGptRoute } from "../../chatgpt/route";
import type { ProductConfigurationService } from "../../settings/product";
import type { ProductConfigurationResult } from "../../ipc/configuration/contract";
import type { DesktopGoCore } from "../../engine/host";
import type { DesktopAdmission } from "../../host/admission";
import type { connectorCells } from "../../host/state";
import type { OperationsStore } from "../../operations/store";
import { createConnectorPing } from "./ping";
import { createConnectorCommands } from "./command";
import { ComputerLifetime } from "./lifetime";
import { connectorSupervisor } from "./supervisor";

// The connector host: what the window shows of the one Secure MCP connector,
// the owner's commands over it and the Ping.
// Supervision is built with the assembly; each of the others is built once, on
// first use. Main keeps every owner; what it declares after this call arrives
// as a function.

/** The assembled host, as the configuration assembly takes it. */
export type ConnectorHost = ReturnType<typeof assembleConnector>;

export type ConnectorAssemblyPorts = Readonly<{
  state: ReturnType<typeof connectorCells>;
  configuration: () => ProductConfigurationService | null;
  desktopGoCore: () => DesktopGoCore | null;
  window: () => BrowserWindow | null;
  chatGptRoute: () => ChatGptRoute | null;
  powerMonitor: () => Pick<PowerMonitor, "on" | "removeListener">;
  desktopAdmission: DesktopAdmission;
  buildIdentity: Readonly<{ buildId: string }>;
  isolatedE2EHome: string | undefined;
  operationsStore: () => OperationsStore;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
    connectorAttempt?: Extract<
      ProductConfigurationResult,
      { ok: false }
    >["connectorAttempt"],
  ) => ProductConfigurationResult;
  embeddedBrowserEnabled: () => boolean;
}>;

export function assembleConnector(ports: ConnectorAssemblyPorts) {
  const { state, desktopAdmission, buildIdentity } = ports;
  const { configurationFailure } = ports;
  const { operationsStore, embeddedBrowserEnabled } = ports;

  // Connector supervision reads each owner below when a predicate runs. It is
  // built with the assembly, where its status tracker always was.
  const supervisor = connectorSupervisor({
    configuration: ports.configuration,
    secureMcpConnectorRuntime: state.runtime.get,
    desktopGoCore: ports.desktopGoCore,
    window: ports.window,
    quitInProgress: () => desktopAdmission.quitInProgress,
    connectorTaskAdmission: () => desktopAdmission.occupied("connector-task"),
    workspaceMutationAdmission: () =>
      desktopAdmission.occupied("workspace-mutation"),
    operationsStore,
    buildId: buildIdentity.buildId,
    isolatedE2EHome: ports.isolatedE2EHome,
    powerMonitor: ports.powerMonitor,
  });

  const lifetime = new ComputerLifetime(
    () => ports.desktopGoCore()?.lifetime ?? null,
  );

  function connectorCommands() {
    return (connectorCommandsCache ??= createConnectorCommands({
      connection: () => ports.desktopGoCore()?.connection ?? null,
      desktopAdmission,
      setStartInFlight: state.startInFlight.set,
      operationsStore,
      configurationFailure,
      observeStatus: (moment) => {
        if (moment === "stopping") supervisor.connectorConnection.invalidate();
        // The passive timer runs every 30 seconds; presentation must not wait
        // for its next tick.
        else
          void supervisor.connectorConnection
            .sample()
            .then(supervisor.currentConnectionStatus)
            .catch(() => undefined);
      },
    }));
  }
  let connectorCommandsCache: ReturnType<
    typeof createConnectorCommands
  > | null = null;

  function connectorPing() {
    return (connectorPingCache ??= createConnectorPing({
      configuration: ports.configuration,
      chatGptRoute: ports.chatGptRoute,
      desktopAdmission,
      configurationFailure,
      embeddedBrowserEnabled,
    }));
  }
  let connectorPingCache: ReturnType<typeof createConnectorPing> | null = null;

  return {
    ...supervisor,
    lifetime,
    commands: connectorCommands,
    ping: connectorPing,
  };
}
