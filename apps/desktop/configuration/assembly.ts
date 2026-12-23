import { chmod, lstat, mkdtemp, realpath, rm } from "node:fs/promises";
import { captureChatStartupProfile } from "../chat/startup";
import { AccountObservationConfirmation } from "../chat/confirmation";
import { ReadAccountConfirmation } from "../chat/verification";
import type { BrowserWindow } from "electron";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import type { ProductConfigurationService } from "./product";
import type { DesktopGoCore } from "../core/host";
import type { DesktopAdmission } from "../host/admission";
import type { desktopStatePaths } from "../host/paths";
import type { OperationsStore } from "../operations/store";
import { ReadConversationClient } from "../bridge/conversation";
import { connectorAppBindingCurrent } from "../connector/check";
import type { ConnectorHost } from "../connector/assembly";
import type { Cleanups } from "../host/cleanups";
import { ConnectorSetupReplies } from "../connector/setup";
import { createDevProof } from "../dev/proof";
import type { authorityCells, connectorCells } from "../host/state";
import type { recoveryCells, signInCells } from "../host/state";
import {
  discardChatGptAttachments,
  stageChatGptAttachments,
  verifyStagedChatGptAttachments,
} from "../../../src/apps/desktop/chatgpt/staging";
import { runCodexChatGptHostRoute } from "../provider/route";
import { runCodexHostSmoke } from "../../../src/apps/desktop/codex-host-smoke";
import { probeCodexHost } from "../provider/probe";
import { runCodexNativeAgentCheck } from "../../../src/apps/desktop/codex-native-agent-check";
import { CodexAgentWorkspaceProbe } from "../task/probe";
import { launchCodexAppServer } from "../provider/process";
import { configurationAdmission } from "./admission";
import { createMarkRecheck } from "./recheck";
import { createConfigurationReplyFault } from "./fault";
import { currentConnectorAttachment } from "../connector/wait";
import { isolatedDevMcpProofAllowed } from "../host/settings";
import { discoverExecutables } from "../host/discovery";
import {
  applyFarolModelConfigBlock,
  applyFarolModelProviderSelection,
  previewFarolModelConfigBlock,
  previewFarolModelProviderSelection,
  rollbackFarolModelConfigBlock,
  rollbackFarolModelProviderSelection,
} from "../model/block";
import { runRouteBHostCheck } from "../runtime/check";
import { ROUTE_B_MODEL } from "../runtime/route";
import { computerConnectorAdmission } from "../recovery/fence";
import { writeSupportExport } from "../../../src/apps/desktop/support-export";
import { workspaceDescriptor } from "../../../src/apps/desktop/workspace-descriptor";
import { channels } from "../../../src/pkg/ipc/channels";
import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type { WorkspaceConfigurationCommand } from "./quiesce";
import { selectedConnectorApp } from "../../../src/pkg/product-settings/connector-app-selection";
import { connectorRuntimeUncertain } from "../../../src/pkg/product-settings/uncertainty";
import { connectorWorkspaceSelection } from "../../../src/pkg/product-settings/choice";
import { createConfigurationChatgpt } from "./chatgpt";
import { createConfigurationComputer } from "./computer";
import { createConfigurationConnector } from "./connector";
import { createConfigurationDeep } from "./deep";
import { createConfigurationDispatch } from "./dispatch";
import { createConfigurationDrain } from "./drain";
import { createConfigurationHost } from "./host";
import { createConfigurationModel } from "./model";
import { createConfigurationObserved } from "./observed";
import { createConfigurationPipeline } from "./pipeline";
import { createConfigurationSupport } from "./support";

// The configuration host: the product command pipeline and every command
// family behind it. Each part is built once, on first use; only the E2E reply
// fault and the setup replies exist from the start. Main keeps every owner and
// lends its `let`s as getters and setters, and the concrete module classes,
// which application code does not import.

type PortsOf<Factory extends (ports: never) => unknown> =
  Parameters<Factory>[0];

type Chatgpt = PortsOf<typeof createConfigurationChatgpt>;
type Computer = PortsOf<typeof createConfigurationComputer>;
type Connector = PortsOf<typeof createConfigurationConnector>;
type Deep = PortsOf<typeof createConfigurationDeep>;
type DevProof = PortsOf<typeof createDevProof>;
type Drain = PortsOf<typeof createConfigurationDrain>;
type Host = PortsOf<typeof createConfigurationHost>;
type Model = PortsOf<typeof createConfigurationModel>;
type Observed = PortsOf<typeof createConfigurationObserved>;
type Support = PortsOf<typeof createConfigurationSupport>;

/** Named as members: a quoted constant name reads as a produced outcome code. */
export type ProofPaths = {
  DEV_MCP_PROOF_ALLOWED_PATH: "sentinel.txt";
  DEV_MCP_PROOF_DENIED_PATH: "outside-link.txt";
};
type Constants = ProofPaths & { SIGN_IN_WINDOW_TITLE: string };

export type ConfigurationAssemblyPorts = Readonly<
  Constants &
    Pick<
      Chatgpt,
      | "chatGptE2eOrigin"
      | "goChatStartupProfile"
      | "setDirectChatStart"
      | "setGoReadonlyConversation"
      | "setPendingChatGptReadonlyTask"
      | "setPendingChatGptAttachmentTask"
      | "attachmentStagingReady"
      | "setAttachmentStagingReady"
      | "chatGptSignInBlocked"
      | "readonlyAccountConfirmations"
      | "applyLayout"
      | "chatGptConversationContinuity"
      | "retainChatGptConversation"
      | "chatGptJournalObservation"
      | "chatGptAppPreSubmitObservation"
      | "chatGptAttachmentTaskPreview"
      | "chatGptReadonlyTaskPreview"
      | "attachmentStagingFailure"
      | "discardPreparedChatGptTask"
      | "discardPreparedReadonlyTask"
      | "withdrawGoReadonlyAdmission"
      | "readonlyAccountCurrent"
      | "selectedChatGptAttachmentPaths"
    > &
    Pick<
      Computer,
      | "getPendingWorkspacePick"
      | "setPendingWorkspacePick"
      | "selectedWorkspace"
      | "measuredRootIdentity"
      | "inspectOwnerWorkspace"
      | "verifiedProductWorkspace"
      | "listOwnerWorkspace"
      | "compiledGoCore"
      | "verificationWorkspaceAction"
      | "getPendingWorkspaceEdit"
      | "setPendingWorkspaceEdit"
      | "selectedWorkspaceFile"
      | "goWorkspaceEditResult"
      | "workspaceMutationFailure"
      | "workspaceCommandFailure"
      | "workspaceReadFailure"
    > &
    Pick<
      Host,
      | "activeCodexAgentCheck"
      | "setActiveCodexAgentCheck"
      | "activeProductAgentSession"
      | "pendingProductAgentTaskId"
      | "hostCheckClients"
      | "selectedCodexExecutable"
      | "e2eCodexExecutable"
      | "verifyCodexExecutable"
      | "reverifyDiscoveredCandidate"
      | "codexHostRuntimeRoot"
      | "codexHostProcessHomePath"
      | "codexHostHomeOption"
      | "codexAgentCheckWorkspace"
      | "tempPath"
      | "SharedCodexProxyHost"
      | "ReadCodexModelCatalogue"
      | "PhysicalCodexHandoffAuthority"
      | "exactProject"
      | "CodexNativeAgentHost"
      | "PrivateAssignmentStore"
      | "writeStderr"
    > &
    Pick<
      Connector,
      | "selectedTunnelClientExecutable"
      | "e2eTunnelClientExecutable"
      | "verifyTunnelClientExecutable"
      | "clearConnectorVerificationReceipt"
      | "directory"
    > &
    Pick<
      Model,
      | "modelLifecycle"
      | "farolModelProviderSpec"
      | "farolModelCodexConfigPath"
      | "farolModelCodexHostPresence"
    > &
    Pick<
      Support,
      | "selectedSupportExportTarget"
      | "productTasksState"
      | "runtimeState"
      | "runtimeError"
      | "productAgentCapabilityAvailable"
      | "taskCountsBeforeRuntimeExit"
      | "streamControllers"
      | "pendingComputer"
      | "taskSurfaceFailures"
      | "openExternal"
    > &
    Pick<
      Deep,
      "section" | "shellOverlay" | "promotionFence" | "currentSurfaceLayout"
    > &
    Pick<
      DevProof,
      | "claimDevMcpProofAttempt"
      | "createDevMcpProofFixture"
      | "readDevMcpProofPreparation"
      | "readDevMcpProofReceipt"
      | "writeDevMcpProofPreparation"
      | "runtime"
    > &
    Pick<
      Drain,
      | "ownerComputerConsentDigest"
      | "savedChatBridgeRuntime"
      | "clearAndConfirmOriginalConnectorVerificationReceipt"
    > &
    Pick<
      Observed,
      | "deepTestAcknowledgements"
      | "deepTestRequests"
      | "readonlyAccountCommands"
    > & {
      /** The connector host this one drives; see connector/assembly. */
      connector: ConnectorHost;
      connectorState: ReturnType<typeof connectorCells>;
      authority: ReturnType<typeof authorityCells>;
      recovery: ReturnType<typeof recoveryCells>;
      signIn: ReturnType<typeof signInCells>;
      env: NodeJS.ProcessEnv;
      configuration: () => ProductConfigurationService | null;
      desktopGoCore: () => DesktopGoCore | null;
      window: () => BrowserWindow | null;
      chatGptRoute: () => ChatGptRoute | null;
      chatGptTaskJournal: () => ReturnType<Chatgpt["chatGptTaskJournal"]>;
      directChatStart: () => ReturnType<Chatgpt["directChatStart"]>;
      goReadonlyConversation: () => ReturnType<
        Chatgpt["goReadonlyConversation"]
      >;
      pendingChatGptReadonlyTask: () => ReturnType<
        Chatgpt["pendingChatGptReadonlyTask"]
      >;
      pendingChatGptAttachmentTask: () => ReturnType<
        Chatgpt["pendingChatGptAttachmentTask"]
      >;
      selectedTaskId: () => string;
      browserHomeSurfaceOpen: () => boolean;
      setBrowserHomeSurfaceOpen: (value: boolean) => void;
      summaryFenceRecovery: () => ReturnType<Deep["summaryFenceRecovery"]>;
      routeBRuntime: () => ReturnType<Host["routeBRuntime"]> &
        ReturnType<Support["routeBRuntime"]>;
      desktopAdmission: DesktopAdmission;
      liveTaskRoutes: Map<string, ChatGptRoute>;
      buildIdentity: Chatgpt["buildIdentity"] &
        ReturnType<Host["buildIdentity"]> &
        Support["buildIdentity"];
      buildEnvironment: DevProof["buildEnvironment"];
      runtimeEnvironment: DevProof["runtimeEnvironment"] &
        Chatgpt["runtimeEnvironment"];
      activeDesktopIdentity: Chatgpt["activeDesktopIdentity"];
      nativeWorkspace: DevProof["nativeWorkspace"];
      /** The workspace read the ChatGPT commands take: the result, unhosted. */
      chatGptWorkspace: Chatgpt["nativeWorkspace"];
      operationsStore: () => OperationsStore;
      statePaths: () => ReturnType<typeof desktopStatePaths>;
      configurationFailure: (
        code: Extract<ProductConfigurationResult, { ok: false }>["error"],
        connectorAttempt?: Extract<
          ProductConfigurationResult,
          { ok: false }
        >["connectorAttempt"],
      ) => ProductConfigurationResult;
      transitionRefusal: () => ProductConfigurationResult;
      codexAgentOperationActive: () => boolean;
      chatGptTaskAdmissionReady: () => boolean;
      /** Where Quit learns of every attachment discard; see host/cleanups. */
      stagingCleanups: Cleanups;
      embeddedBrowserEnabled: () => boolean;
      chatGptConversationAdmissionFailure: () => ProductConfigurationResult | null;
    }
>;

export function assembleConfiguration(ports: ConfigurationAssemblyPorts) {
  const { connector, connectorState, authority, recovery, signIn } = ports;
  const { configuration, desktopGoCore, configurationFailure } = ports;
  const { desktopAdmission, operationsStore, statePaths } = ports;
  const secureMcpConnectorRuntime = connectorState.runtime.get;
  const connectorStartInFlight = connectorState.startInFlight.get;
  const activeAuthorityChangeKind = authority.activeKind.get;
  const setActiveAuthorityChangeKind = authority.activeKind.set;
  const authorityTransitions = authority.transitions;
  const buildIdentity = () => ports.buildIdentity;
  const { computerMcpLifecycle, stopAndConfirmComputerMcp } = connector;

  // The E2E reply fault: one process-wide budget of dropped replies, built once
  // from the environment and lent to the dispatch by reference.
  const configurationReplyFault = createConfigurationReplyFault(ports.env);
  const connectorSetupReplies = new ConnectorSetupReplies();

  // Every command passes the file mark owner, which settles an unknown file
  // outcome once the command that recorded or delivered it has answered.
  function configureProduct(
    value: unknown,
  ): Promise<ProductConfigurationResult> {
    return markRecheck().around(value, () =>
      configurationDispatch().configureProduct(value),
    );
  }

  function markRecheck() {
    return (markRecheckCache ??= createMarkRecheck({
      configuration,
      buildId: () => ports.buildIdentity.buildId,
      desktopAdmission,
      authorityTransitions,
      codexAgentOperationActive: ports.codexAgentOperationActive,
      connectorStartInFlight,
      connector: secureMcpConnectorRuntime,
      coreAvailable: () => desktopGoCore() !== null,
      measuredRootIdentity: ports.measuredRootIdentity,
      command: (command) => configurationDispatch().configureProduct(command),
      stopConnector: () =>
        stopAndConfirmComputerMcp(
          secureMcpConnectorRuntime(),
          null,
          desktopGoCore(),
        ),
      startConnector: () =>
        connector.start().startSecureMcpConnector(false, true),
      cancelConnectorStart: () =>
        connectorState.startCancellation.get()?.abort(),
      changed: () => {
        const window = ports.window();
        if (window && !window.isDestroyed())
          window.webContents.send(channels.configurationChanged);
      },
    }));
  }
  let markRecheckCache: ReturnType<typeof createMarkRecheck> | null = null;

  function configurationPipeline() {
    return (configurationPipelineCache ??= createConfigurationPipeline({
      configuration,
      desktopGoCore,
      connectorRunning: () => secureMcpConnectorRuntime()?.isRunning() === true,
      connectorStartInFlight,
      desktopAdmission,
      authorityTransitions,
      activeAuthorityChangeKind,
      setActiveAuthorityChangeKind,
      codexAgentOperationActive: ports.codexAgentOperationActive,
      configurationFailure,
      computerMcpLifecycle,
      configureDrainedWorkspaceChange,
      deliverConfigurationReply,
      configureAdmittedProduct,
      transitionRefusal: ports.transitionRefusal,
    }));
  }
  let configurationPipelineCache: ReturnType<
    typeof createConfigurationPipeline
  > | null = null;

  function configurationDrain() {
    return (configurationDrainCache ??= createConfigurationDrain({
      configuration,
      secureMcpConnectorRuntime,
      desktopGoCore,
      desktopAdmission,
      connectorStartInFlight,
      transitionRefusal: ports.transitionRefusal,
      configurationFailure,
      authorityTransitions,
      activeAuthorityChangeKind,
      setActiveAuthorityChangeKind,
      codexAgentOperationActive: ports.codexAgentOperationActive,
      computerMcpLifecycle,
      stopAndConfirmComputerMcp,
      savedChatBridgeRuntime: ports.savedChatBridgeRuntime,
      statePaths,
      configureAdmittedProduct,
      ownerComputerConsentDigest: ports.ownerComputerConsentDigest,
      connectorRuntimeUncertain,
      clearAndConfirmOriginalConnectorVerificationReceipt:
        ports.clearAndConfirmOriginalConnectorVerificationReceipt,
    }));
  }
  let configurationDrainCache: ReturnType<
    typeof createConfigurationDrain
  > | null = null;

  function configurationComputer() {
    return (configurationComputerCache ??= createConfigurationComputer({
      configuration,
      codexAgentOperationActive: ports.codexAgentOperationActive,
      configurationFailure,
      getPendingWorkspacePick: ports.getPendingWorkspacePick,
      setPendingWorkspacePick: ports.setPendingWorkspacePick,
      selectedWorkspace: ports.selectedWorkspace,
      measuredRootIdentity: ports.measuredRootIdentity,
      inspectOwnerWorkspace: ports.inspectOwnerWorkspace,
      buildIdentity,
      workspaceReadFailure: ports.workspaceReadFailure,
      desktopAdmission,
      secureMcpConnectorRuntime,
      runtime: ports.runtime,
      verifiedProductWorkspace: ports.verifiedProductWorkspace,
      listOwnerWorkspace: ports.listOwnerWorkspace,
      desktopGoCore,
      compiledGoCore: ports.compiledGoCore,
      verificationWorkspaceAction: ports.verificationWorkspaceAction,
      getPendingWorkspaceEdit: ports.getPendingWorkspaceEdit,
      setPendingWorkspaceEdit: ports.setPendingWorkspaceEdit,
      selectedWorkspaceFile: ports.selectedWorkspaceFile,
      goWorkspaceEditResult: ports.goWorkspaceEditResult,
      statePaths,
      workspaceMutationFailure: ports.workspaceMutationFailure,
      workspaceCommandFailure: ports.workspaceCommandFailure,
    }));
  }
  let configurationComputerCache: ReturnType<
    typeof createConfigurationComputer
  > | null = null;

  function configurationConnector() {
    return (configurationConnectorCache ??= createConfigurationConnector({
      authorityTransitions,
      setActiveAuthorityChangeKind,
      observeConnectorStart: (work) =>
        connector.start().observeConnectorStart(work),
      startAdmittedSecureMcpConnector: (...args) =>
        connector.start().startAdmittedSecureMcpConnector(...args),
      configureAdmittedProduct,
      deliverConfigurationReply,
      configuration,
      connectorCredentialStore: connectorState.credentialStore.get,
      secureMcpConnectorRuntime,
      desktopGoCore,
      buildIdentity,
      desktopAdmission,
      configurationFailure,
      selectedTunnelClientExecutable: ports.selectedTunnelClientExecutable,
      e2eTunnelClientExecutable: ports.e2eTunnelClientExecutable,
      directory: ports.directory,
      verifyTunnelClientExecutable: ports.verifyTunnelClientExecutable,
      startSecureMcpConnector: (...args) =>
        connector.start().startSecureMcpConnector(...args),
      checkSecureMcpAttachment: (...args) =>
        connector.check().checkSecureMcpAttachment(...args),
      verifySecureMcpApp: connector.verifySecureMcpApp,
      recordConnectorRuntime: (...args) =>
        connector.start().recordConnectorRuntime(...args),
      stopAndConfirmComputerMcp,
      statePaths,
      clearConnectorVerificationReceipt:
        ports.clearConnectorVerificationReceipt,
      captureConnectorStop: connector.captureConnectorStop,
      ownerStoppedCurrent: connector.ownerStoppedCurrent,
      completedOwnerStop: connector.completedOwnerStop,
      observedConnectorHealth: connector.observedConnectorHealth,
      connectorConnection: connector.connectorConnection,
      currentConnectionStatus: connector.currentConnectionStatus,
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

  function configurationHost() {
    return (configurationHostCache ??= createConfigurationHost({
      configuration,
      desktopGoCore,
      compiledGoCore: ports.compiledGoCore,
      routeBRuntime: ports.routeBRuntime,
      activeCodexAgentCheck: ports.activeCodexAgentCheck,
      setActiveCodexAgentCheck: ports.setActiveCodexAgentCheck,
      activeProductAgentSession: ports.activeProductAgentSession,
      pendingProductAgentTaskId: ports.pendingProductAgentTaskId,
      hostCheckClients: ports.hostCheckClients,
      buildIdentity,
      desktopAdmission,
      authorityTransitions,
      configurationFailure,
      transitionRefusal: ports.transitionRefusal,
      codexAgentOperationActive: ports.codexAgentOperationActive,
      selectedCodexExecutable: ports.selectedCodexExecutable,
      e2eCodexExecutable: ports.e2eCodexExecutable,
      verifyCodexExecutable: ports.verifyCodexExecutable,
      reverifyDiscoveredCandidate: ports.reverifyDiscoveredCandidate,
      discoverExecutables,
      probeCodexHost,
      statePaths,
      chatGptTaskAdmissionReady: ports.chatGptTaskAdmissionReady,
      runRouteBHostCheck,
      runCodexChatGptHostRoute,
      runCodexHostSmoke,
      runCodexNativeAgentCheck,
      launchCodexAppServer,
      codexHostRuntimeRoot: ports.codexHostRuntimeRoot,
      codexHostProcessHomePath: ports.codexHostProcessHomePath,
      codexHostHomeOption: ports.codexHostHomeOption,
      codexAgentCheckWorkspace: ports.codexAgentCheckWorkspace,
      tempPath: ports.tempPath,
      ROUTE_B_MODEL,
      SharedCodexProxyHost: ports.SharedCodexProxyHost,
      ReadCodexModelCatalogue: ports.ReadCodexModelCatalogue,
      PhysicalCodexHandoffAuthority: ports.PhysicalCodexHandoffAuthority,
      exactProject: ports.exactProject,
      CodexNativeAgentHost: ports.CodexNativeAgentHost,
      CodexAgentWorkspaceProbe,
      PrivateAssignmentStore: ports.PrivateAssignmentStore,
      fileSystem: { chmod, lstat, mkdtemp, realpath, rm },
      writeStderr: ports.writeStderr,
    }));
  }
  let configurationHostCache: ReturnType<
    typeof createConfigurationHost
  > | null = null;

  function configurationModel() {
    return (configurationModelCache ??= createConfigurationModel({
      configuration,
      modelLifecycle: ports.modelLifecycle,
      configurationFailure,
      farolModelProviderSpec: ports.farolModelProviderSpec,
      farolModelCodexConfigPath: ports.farolModelCodexConfigPath,
      farolModelCodexHostPresence: ports.farolModelCodexHostPresence,
      previewFarolModelConfigBlock,
      previewFarolModelProviderSelection,
      applyFarolModelConfigBlock,
      applyFarolModelProviderSelection,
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
      writeSupportExport,
      buildIdentity: ports.buildIdentity,
      runtimeState: ports.runtimeState,
      runtimeError: ports.runtimeError,
      runtime: ports.runtime,
      productAgentCapabilityAvailable: ports.productAgentCapabilityAvailable,
      routeBRuntime: ports.routeBRuntime,
      taskCountsBeforeRuntimeExit: ports.taskCountsBeforeRuntimeExit,
      streamControllers: ports.streamControllers,
      pendingComputer: ports.pendingComputer,
      taskSurfaceFailures: ports.taskSurfaceFailures,
      chatGptRoute: ports.chatGptRoute,
      setupSignInCheck: signIn.check.get,
      desktopAdmission,
      activeAuthorityChangeKind,
    }));
  }
  let configurationSupportCache: ReturnType<
    typeof createConfigurationSupport
  > | null = null;

  function configurationDeep() {
    return (configurationDeepCache ??= createConfigurationDeep({
      configuration,
      desktopGoCore,
      secureMcpConnectorRuntime,
      chatGptRoute: ports.chatGptRoute,
      liveTaskRoutes: ports.liveTaskRoutes,
      selectedTaskId: ports.selectedTaskId,
      section: ports.section,
      shellOverlay: ports.shellOverlay,
      browserHomeSurfaceOpen: ports.browserHomeSurfaceOpen,
      setBrowserHomeSurfaceOpen: ports.setBrowserHomeSurfaceOpen,
      deepTestRecoveryReady: recovery.deepTestsReady.get,
      setDeepTestRecoveryReady: recovery.deepTestsReady.set,
      recoverableDeepTests: recovery.deepTests.get,
      setRecoverableDeepTests: recovery.deepTests.set,
      pendingChatGptReadonlyTask: ports.pendingChatGptReadonlyTask,
      pendingChatGptAttachmentTask: ports.pendingChatGptAttachmentTask,
      recoverableChatGptTask: recovery.task.get,
      connectorStartInFlight,
      summaryFenceRecovery: ports.summaryFenceRecovery,
      desktopAdmission,
      promotionFence: ports.promotionFence,
      buildIdentity: ports.buildIdentity,
      statePaths,
      configurationFailure,
      chatGptConversationAdmissionFailure:
        ports.chatGptConversationAdmissionFailure,
      currentSurfaceLayout: ports.currentSurfaceLayout,
      connectorRuntimeUncertain,
      computerConnectorAdmission,
      currentConnectorAttachment,
      selectedConnectorApp,
      connectorWorkspaceSelection,
      connectorAppBindingCurrent,
    }));
  }
  let configurationDeepCache: ReturnType<
    typeof createConfigurationDeep
  > | null = null;

  function configurationChatgpt() {
    return (configurationChatgptCache ??= createConfigurationChatgpt({
      configuration,
      chatGptRoute: ports.chatGptRoute,
      chatGptE2eOrigin: ports.chatGptE2eOrigin,
      desktopGoCore,
      goChatStartupProfile: ports.goChatStartupProfile,
      directChatStart: ports.directChatStart,
      setDirectChatStart: ports.setDirectChatStart,
      goReadonlyConversation: ports.goReadonlyConversation,
      setGoReadonlyConversation: ports.setGoReadonlyConversation,
      pendingChatGptReadonlyTask: ports.pendingChatGptReadonlyTask,
      setPendingChatGptReadonlyTask: ports.setPendingChatGptReadonlyTask,
      pendingChatGptAttachmentTask: ports.pendingChatGptAttachmentTask,
      setPendingChatGptAttachmentTask: ports.setPendingChatGptAttachmentTask,
      recoverableChatGptTask: recovery.task.get,
      setRecoverableChatGptTask: recovery.task.set,
      recoverableChatGptObservationPersisted: recovery.observationPersisted.get,
      setRecoverableChatGptObservationPersisted:
        recovery.observationPersisted.set,
      chatGptConversationStore: recovery.conversationStore.get,
      setChatGptConversation: recovery.conversation.set,
      chatGptTaskJournal: ports.chatGptTaskJournal,
      chatGptSignInGeneration: signIn.generation.get,
      setChatGptSignInGeneration: signIn.generation.set,
      chatGptSignInOpenGeneration: signIn.openGeneration.get,
      setChatGptSignInOpenGeneration: signIn.openGeneration.set,
      setChatGptSignInOutcome: signIn.outcome.set,
      selectedTaskId: ports.selectedTaskId,
      browserHomeSurfaceOpen: ports.browserHomeSurfaceOpen,
      setBrowserHomeSurfaceOpen: ports.setBrowserHomeSurfaceOpen,
      setSetupSignInCheck: signIn.check.set,
      attachmentStagingReady: ports.attachmentStagingReady,
      setAttachmentStagingReady: ports.setAttachmentStagingReady,
      desktopAdmission,
      chatGptSignInBlocked: ports.chatGptSignInBlocked,
      liveTaskRoutes: ports.liveTaskRoutes,
      promotionFence: ports.promotionFence,
      readonlyAccountConfirmations: ports.readonlyAccountConfirmations,
      buildIdentity: ports.buildIdentity,
      activeDesktopIdentity: ports.activeDesktopIdentity,
      runtimeEnvironment: ports.runtimeEnvironment,
      compiledGoCore: ports.compiledGoCore(),
      nativeWorkspace: ports.chatGptWorkspace,
      SIGN_IN_WINDOW_TITLE: ports.SIGN_IN_WINDOW_TITLE,
      statePaths,
      configurationFailure,
      embeddedBrowserEnabled: ports.embeddedBrowserEnabled,
      applyLayout: ports.applyLayout,
      chatGptConversationContinuity: ports.chatGptConversationContinuity,
      chatGptConversationAdmissionFailure:
        ports.chatGptConversationAdmissionFailure,
      retainChatGptConversation: ports.retainChatGptConversation,
      chatGptJournalObservation: ports.chatGptJournalObservation,
      chatGptAppPreSubmitObservation: ports.chatGptAppPreSubmitObservation,
      chatGptAttachmentTaskPreview: ports.chatGptAttachmentTaskPreview,
      chatGptReadonlyTaskPreview: ports.chatGptReadonlyTaskPreview,
      attachmentStagingFailure: ports.attachmentStagingFailure,
      discardPreparedChatGptTask: ports.discardPreparedChatGptTask,
      discardPreparedReadonlyTask: ports.discardPreparedReadonlyTask,
      withdrawGoReadonlyAdmission: ports.withdrawGoReadonlyAdmission,
      readonlyAccountCurrent: ports.readonlyAccountCurrent,
      selectedChatGptAttachmentPaths: ports.selectedChatGptAttachmentPaths,
      selectedWorkspaceFile: ports.selectedWorkspaceFile,
      workspaceReadFailure: ports.workspaceReadFailure,
      captureChatStartupProfile,
      stageChatGptAttachments,
      verifyStagedChatGptAttachments,
      // Tracked: the handlers clear their slot before they discard.
      discardChatGptAttachments: (root, operationId) =>
        ports.stagingCleanups.track(() =>
          discardChatGptAttachments(root, operationId),
        ),
      ReadConversationClient,
      AccountObservationConfirmation,
      ReadAccountConfirmation,
    }));
  }
  let configurationChatgptCache: ReturnType<
    typeof createConfigurationChatgpt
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
      suppressConnectorTransportCurrent: () =>
        connector.connectorTransportWatch.current?.suppressCurrent(),
      invalidateConnectorTransport: () =>
        connector.connectorTransportWatch.current?.invalidate(),
      connectorSetupReplies,
      configureSaveAndConnect: (command) =>
        configurationConnector().configureSaveAndConnect(command),
      connectorSetupRefusal: (command, code) =>
        configurationConnector().connectorSetupRefusal(command, code),
      directChatStart: ports.directChatStart,
      goReadonlyConversation: ports.goReadonlyConversation,
      pendingChatGptReadonlyTask: ports.pendingChatGptReadonlyTask,
      readonlyAccountCommands: ports.readonlyAccountCommands,
    }));
  }
  let configurationObservedCache: ReturnType<
    typeof createConfigurationObserved
  > | null = null;

  async function configureDrainedWorkspaceChange(
    command: WorkspaceConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    return configurationDrain().configureDrainedWorkspaceChange(command);
  }

  async function configureNewProductRequest(
    value: unknown,
  ): Promise<ProductConfigurationResult> {
    return configurationPipeline().configureNewProductRequest(value);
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

  function devProof() {
    return (devProofCache ??= createDevProof({
      buildEnvironment: ports.buildEnvironment,
      runtimeEnvironment: ports.runtimeEnvironment,
      isolatedDevMcpProofAllowed,
      configuration,
      chatGptRoute: ports.chatGptRoute,
      secureMcpConnectorRuntime,
      runtime: ports.runtime,
      desktopAdmission,
      buildIdentity: ports.buildIdentity,
      statePaths,
      configurationFailure,
      configurationAdmission,
      codexAgentOperationActive: ports.codexAgentOperationActive,
      chatGptTaskAdmissionReady: ports.chatGptTaskAdmissionReady,
      measuredRootIdentity: ports.measuredRootIdentity,
      workspaceDescriptor,
      nativeWorkspace: ports.nativeWorkspace,
      DEV_MCP_PROOF_ALLOWED_PATH: ports.DEV_MCP_PROOF_ALLOWED_PATH,
      DEV_MCP_PROOF_DENIED_PATH: ports.DEV_MCP_PROOF_DENIED_PATH,
      readDevMcpProofPreparation: ports.readDevMcpProofPreparation,
      writeDevMcpProofPreparation: ports.writeDevMcpProofPreparation,
      createDevMcpProofFixture: ports.createDevMcpProofFixture,
      claimDevMcpProofAttempt: ports.claimDevMcpProofAttempt,
      readDevMcpProofReceipt: ports.readDevMcpProofReceipt,
    }));
  }
  let devProofCache: ReturnType<typeof createDevProof> | null = null;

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
      devProof: () => devProof(),
      configurationHost: () => configurationHost(),
      configurationModel: () => configurationModel(),
    }));
  }
  let configurationDispatchCache: ReturnType<
    typeof createConfigurationDispatch
  > | null = null;

  return {
    configureProduct,
    /** The launch resume, which settles a saved file mark first. */
    resumeSavedConnector: (
      ...args: Parameters<ReturnType<typeof createMarkRecheck>["resume"]>
    ) => markRecheck().resume(...args),
    /** Read by the bootstrap: nothing is retained before the owner exists. */
    credentialRecovery: () =>
      configurationConnectorCache?.credentialRecovery() ?? null,
  };
}
