import type { ConfigurationAssemblyPorts } from "./composition";
export type { ConfigurationAssemblyPorts } from "./composition";
import { assembleComputer } from "./computer/assembly";
import { assembleChatgpt } from "./chatgpt/assembly";
import { changesComputerAuthority } from "./computer/authority";
import { ConnectorSetupReplies } from "../connector/setup";
import { answeredCommands } from "../connector/launch";
import { createConnectorStops } from "../connector/stops";
import { createConfigurationReplyFault } from "./fault";
import {
  rollbackFarolModelConfigBlock,
  rollbackFarolModelProviderSelection,
} from "../model/block";
import { channels } from "../ipc/channels";
import {
  ProductConfigurationCommandSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../ipc/configuration/contract";
import { createConfigurationConnector } from "./connector/commands";
import { createConfigurationDispatch } from "./dispatch";
import { createConfigurationModel } from "./model/commands";
import { createConfigurationObserved } from "./observed";
import { createConfigurationRequest } from "./request";
import { createConfigurationSupport } from "./support/commands";

// The configuration host: the product command pipeline and every command
// family behind it. Each part is built once, on first use; only the E2E reply
// fault and the setup replies exist from the start. Main keeps every owner and
// lends its `let`s as getters and setters, and the concrete module classes,
// which application code does not import.

export function assembleConfiguration(ports: ConfigurationAssemblyPorts) {
  const { connector, connectorState, recovery, signIn } = ports;
  const { configuration, desktopGoCore, configurationFailure } = ports;
  const { desktopAdmission, operationsStore } = ports;
  const secureMcpConnectorRuntime = connectorState.runtime.get;
  const connectorStartInFlight = connectorState.startInFlight.get;
  const buildIdentity = () => ports.buildIdentity;

  // The E2E reply fault: one process-wide budget of dropped replies, built once
  // from the environment and lent to the dispatch by reference.
  const configurationReplyFault = createConfigurationReplyFault(ports.env);
  const connectorSetupReplies = new ConnectorSetupReplies();

  // Once a command was answered Go looks again, and over an unknown file mark
  // the reply says what Go does about it.
  const around = answeredCommands(() => desktopGoCore()?.connection ?? null);
  const connectorStops = createConnectorStops(
    changesComputerAuthority,
    desktopGoCore,
  );
  function configureProduct(
    value: unknown,
  ): Promise<ProductConfigurationResult> {
    // Reading a receipt must not register a stop or wake the connector.
    const parsed = ProductConfigurationCommandSchema.safeParse(value);
    if (
      parsed.success &&
      parsed.data.kind === "computer.guide-folder" &&
      parsed.data.observe
    )
      return configurationDispatch().configureProduct(parsed.data);
    return around(() =>
      connectorStops.around(value, () =>
        configurationDispatch().configureProduct(value),
      ),
    );
  }

  function configurationRequest() {
    return (configurationRequestCache ??= createConfigurationRequest({
      configuration,
      desktopAdmission,
      configurationFailure,
      configureAdmittedProduct,
      deliverConfigurationReply,
    }));
  }
  let configurationRequestCache: ReturnType<
    typeof createConfigurationRequest
  > | null = null;

  function configurationConnector() {
    return (configurationConnectorCache ??= createConfigurationConnector({
      authority: ports.desktopAuthority,
      connectorCommands: connector.commands,
      deliverConfigurationReply,
      configuration,
      secureMcpConnectorRuntime,
      desktopGoCore,
      buildIdentity,
      desktopAdmission,
      configurationFailure,
      e2eTunnelClientExecutable: ports.e2eTunnelClientExecutable,
      directory: ports.directory,
      verifyTunnelClientExecutable: ports.verifyTunnelClientExecutable,
      checkSecureMcpAttachment: (...args) =>
        connector.check().checkSecureMcpAttachment(...args),
      verifySecureMcpApp: connector.verifySecureMcpApp,
      observedConnectorHealth: connector.observedConnectorHealth,
      // The retained recovery changed or was dropped: the window re-reads it.
      credentialRecoveryChanged: () => {
        const window = ports.window();
        if (window && !window.isDestroyed())
          window.webContents.send(channels.configurationChanged);
      },
    }));
  }
  let configurationConnectorCache: ReturnType<
    typeof createConfigurationConnector
  > | null = null;

  const connectorRunning = () =>
    secureMcpConnectorRuntime()?.isRunning() === true;
  // From its start on a connector serves the publication it began with. A start
  // of this window is in flight; one that Go runs by itself is seen.
  const connectorServing = () =>
    connectorRunning() ||
    connectorStartInFlight() !== null ||
    desktopGoCore()?.connection.seen?.starting === true;

  const shared = {
    configuration,
    configurationFailure,
    desktopGoCore,
    desktopAdmission,
  };
  const { configurationComputer, configurationHost, workspaceFiles } =
    assembleComputer(ports, shared, connectorRunning);
  const { configurationDeep, configurationChatgpt } = assembleChatgpt(ports, {
    ...shared,
    recovery,
    signIn,
    secureMcpConnectorRuntime,
    connectorStartInFlight,
    connectorServing,
    workspaceFiles,
  });
  function configurationModel() {
    return (configurationModelCache ??= createConfigurationModel({
      configuration,
      configurationFailure,
      farolModelCodexConfigPath: ports.farolModelCodexConfigPath,
      rollbackFarolModelConfigBlock,
      rollbackFarolModelProviderSelection,
    }));
  }
  let configurationModelCache: ReturnType<
    typeof createConfigurationModel
  > | null = null;

  function configurationSupport() {
    return (configurationSupportCache ??= createConfigurationSupport({
      configuration,
      configurationFailure,
      openExternal: ports.openExternal,
      selectedSupportExportTarget: ports.selectedSupportExportTarget,
      productTasksState: ports.productTasksState,
      operationsStore,
      desktopGoCore,
      supportWithoutCore: ports.supportWithoutCore,
      hostFacts: ports.supportHostFacts,
      buildIdentity: ports.buildIdentity,
      runtimeState: ports.runtimeState,
      runtime: ports.runtime,
      taskSurfaceFailures: ports.taskSurfaceFailures,
      chatGptRoute: ports.chatGptRoute,
      setupSignInCheck: signIn.check.get,
      desktopAdmission,
      authorityChanging: ports.desktopAuthority.changing,
    }));
  }
  let configurationSupportCache: ReturnType<
    typeof createConfigurationSupport
  > | null = null;

  function configurationObserved() {
    return (configurationObservedCache ??= createConfigurationObserved({
      deepTestAcknowledgements: ports.deepTestAcknowledgements,
      deepTestRequests: ports.deepTestRequests,
      configureNewProductRequest,
      configurationFailure,
      cancelStartupConnectorResume: () => {
        connectorState.startupResumeCancelled.set(true);
      },
      connectorSetupReplies,
      configureSaveAndConnect: (command) =>
        configurationConnector().configureSaveAndConnect(command),
      connectorSetupRefusal: (command, code) =>
        configurationConnector().connectorSetupRefusal(command, code),
      directChatStart: ports.directChatStart,
      goReadonlyConversation: ports.goReadonlyConversation,
      pendingChatGptReadonlyTask: ports.pendingChatGptReadonlyTask,
      readonlyAccountCommands: ports.readonlyAccountCommands,
      lostChat: ports.lostChat,
    }));
  }
  let configurationObservedCache: ReturnType<
    typeof createConfigurationObserved
  > | null = null;

  async function configureNewProductRequest(
    value: unknown,
  ): Promise<ProductConfigurationResult> {
    return configurationRequest().configureNewProductRequest(value);
  }

  function deliverConfigurationReply(
    commandKind: string,
    result: ProductConfigurationResult,
  ): ProductConfigurationResult | Promise<ProductConfigurationResult> {
    return configurationDispatch().deliverConfigurationReply(
      commandKind,
      result,
    );
  }

  async function configureAdmittedProduct(
    command: ProductConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    return configurationDispatch().configureAdmittedProduct(command);
  }

  function configurationDispatch() {
    return (configurationDispatchCache ??= createConfigurationDispatch({
      configuration,
      configurationFailure,
      configureProductObserved: (value) =>
        configurationObserved().configureProductObserved(value),
      operationsStore,
      configurationReplyFault,
      connectorCheck: () => connector.check(),
      configurationDeep: () => configurationDeep(),
      configurationComputer: () => configurationComputer(),
      configurationChatgpt: () => configurationChatgpt(),
      configurationSupport: () => configurationSupport(),
      configurationConnector: () => configurationConnector(),
      configurationHost: () => configurationHost(),
      configurationModel: () => configurationModel(),
    }));
  }
  let configurationDispatchCache: ReturnType<
    typeof createConfigurationDispatch
  > | null = null;

  return {
    configureProduct,
    /** What the restart of a lost engine asks before the connector resumes. */
    connectorStops,
    /** Read by the bootstrap: nothing is retained before the owner exists. */
    credentialRecovery: () =>
      configurationConnectorCache?.credentialRecovery() ?? null,
  };
}
