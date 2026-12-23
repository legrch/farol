import { app, shell } from "electron";
import { chatGptWorkspace } from "../chat/workspace";
import { assembleConfiguration } from "../configuration/assembly";
import type { DesktopBase } from "./base";
import type { ChatStep } from "./chat";
import type { NavigationStep } from "./navigation";
import type { ServiceStep } from "./services";
import type { StatusStep } from "./status";
import type { TaskStep } from "./tasks";
import type { ViewStep } from "./views";

// The configuration host; see apps/desktop/configuration/assembly. Every owner
// it reads is built before this step, and it starts nothing.

export function composeConfiguration(
  base: DesktopBase,
  done: TaskStep &
    ServiceStep &
    NavigationStep &
    ChatStep &
    ViewStep &
    StatusStep,
) {
  const { cells, parts } = base;
  const {
    buildIdentity,
    buildEnvironment,
    runtimeEnvironment,
    activeDesktopIdentity,
    statePaths,
  } = base.environment;
  const configurationHosts = assembleConfiguration({
    connector: done.connectorHost,
    connectorState: cells.connector,
    authority: cells.authority,
    recovery: cells.recovery,
    signIn: cells.signIn,
    env: process.env,
    configuration: cells.desk.configuration.get,
    desktopGoCore: cells.desk.goCore.get,
    compiledGoCore: () => base.declarations.compiledGoCore,
    window: cells.view.window.get,
    runtime: cells.run.ready.get,
    runtimeState: cells.run.state.get,
    runtimeError: cells.run.error.get,
    taskCountsBeforeRuntimeExit: cells.taskState.countsBeforeRuntimeExit.get,
    section: cells.surface.section.get,
    shellOverlay: cells.surface.overlay.get,
    selectedTaskId: cells.surface.selectedTaskId.get,
    browserHomeSurfaceOpen: cells.surface.browserHomeOpen.get,
    setBrowserHomeSurfaceOpen: cells.surface.browserHomeOpen.set,
    chatGptRoute: cells.chat.route.get,
    chatGptE2eOrigin: cells.chat.e2eOrigin.get,
    operationLedger: done.operationLedger,
    goChatStartupProfile: cells.chat.startupProfile.get,
    directChatStart: cells.chat.directStart.get,
    setDirectChatStart: cells.chat.directStart.set,
    goReadonlyConversation: cells.chat.readonlyConversation.get,
    setGoReadonlyConversation: cells.chat.readonlyConversation.set,
    pendingChatGptReadonlyTask: cells.chatTask.readonlyTask.get,
    setPendingChatGptReadonlyTask: cells.chatTask.readonlyTask.set,
    pendingChatGptAttachmentTask: cells.chatTask.attachmentTask.get,
    setPendingChatGptAttachmentTask: cells.chatTask.attachmentTask.set,
    attachmentStagingReady: cells.chatTask.stagingReady.get,
    setAttachmentStagingReady: cells.chatTask.stagingReady.set,
    stagingCleanups: cells.chatTask.stagingCleanups,
    getPendingWorkspacePick: cells.work.pick.get,
    setPendingWorkspacePick: cells.work.pick.set,
    getPendingWorkspaceEdit: cells.work.edit.get,
    setPendingWorkspaceEdit: cells.work.edit.set,
    modelLifecycle: cells.desk.modelLifecycle.get,
    summaryFenceRecovery: () => done.contextHost.recovery.get(),
    routeBRuntime: () => done.contextHost.routeB.get(),
    savedChatBridgeRuntime: () => done.bridge.saved.get(),
    openExternal: (url) => shell.openExternal(url),
    tempPath: () => app.getPath("temp"),
    writeStderr: (text) => {
      process.stderr.write(text);
    },
    desktopAdmission: done.desktopAdmission,
    buildIdentity,
    buildEnvironment,
    runtimeEnvironment,
    activeDesktopIdentity,
    SIGN_IN_WINDOW_TITLE: base.environment.signInWindowTitle,
    directory: base.directory,
    statePaths,
    operationsStore: done.operationsStore,
    nativeWorkspace: done.nativeWorkspace,
    chatGptWorkspace: chatGptWorkspace(done.nativeWorkspace),
    verificationWorkspaceAction: done.verificationWorkspaceAction,
    liveTaskRoutes: done.liveTaskRoutes,
    streamControllers: cells.views.streamControllers,
    pendingComputer: cells.views.pendingComputer,
    taskSurfaceFailures: cells.views.taskSurfaceFailures,
    hostCheckClients: cells.work.hostCheckClients,
    chatGptSignInBlocked: done.chatGptSignInBlocked,
    readonlyAccountCommands: done.readonlyAccountCommands,
    readonlyAccountConfirmations: done.readonlyAccountConfirmations,
    deepTestAcknowledgements: done.deepTestAcknowledgements,
    deepTestRequests: done.deepTestRequests,
    configurationFailure: base.configurationFailure,
    transitionRefusal: base.transitionRefusal,
    codexAgentOperationActive: done.codexAgentOperationActive,
    productTasksState: done.productTasksState,
    chatGptTaskAdmissionReady: base.chatGptTaskAdmissionReady,
    embeddedBrowserEnabled: base.embeddedBrowserEnabled,
    applyLayout: done.applyLayout,
    currentSurfaceLayout: done.currentSurfaceLayout,
    selectedWorkspace: done.selectedWorkspace,
    measuredRootIdentity: done.measuredRootIdentity,
    inspectOwnerWorkspace: done.inspectOwnerWorkspace,
    verifiedProductWorkspace: done.verifiedProductWorkspace,
    listOwnerWorkspace: done.listOwnerWorkspace,
    selectedWorkspaceFile: done.selectedWorkspaceFile,
    goWorkspaceEditResult: done.goWorkspaceEditResult,
    workspaceReadFailure: done.workspaceReadFailure,
    workspaceMutationFailure: done.workspaceMutationFailure,
    workspaceCommandFailure: done.workspaceCommandFailure,
    reverifyDiscoveredCandidate: done.reverifyDiscoveredCandidate,
    selectedSupportExportTarget: done.modelHost.selectedSupportExportTarget,
    farolModelProviderSpec: done.modelHost.farolModelProviderSpec,
    farolModelCodexConfigPath: done.modelHost.farolModelCodexConfigPath,
    farolModelCodexHostPresence: done.modelHost.farolModelCodexHostPresence,
    codexHostRuntimeRoot: done.codexHostRuntimeRoot,
    codexHostProcessHomePath: done.codexHostProcessHomePath,
    codexHostHomeOption: done.codexHostHomeOption,
    selectedCodexExecutable: done.selectedCodexExecutable,
    e2eCodexExecutable: done.e2eCodexExecutable,
    verifyCodexExecutable: done.verifyCodexExecutable,
    selectedTunnelClientExecutable: done.selectedTunnelClientExecutable,
    e2eTunnelClientExecutable: done.e2eTunnelClientExecutable,
    verifyTunnelClientExecutable: done.verifyTunnelClientExecutable,
    chatGptConversationContinuity: done.chatGptConversationContinuity,
    chatGptConversationAdmissionFailure:
      done.chatGptConversationAdmissionFailure,
    retainChatGptConversation: done.retainChatGptConversation,
    chatGptJournalObservation: done.chatGptJournalObservation,
    chatGptAppPreSubmitObservation: done.chatGptAppPreSubmitObservation,
    chatGptAttachmentTaskPreview: done.chatGptAttachmentTaskPreview,
    chatGptReadonlyTaskPreview: done.chatGptReadonlyTaskPreview,
    attachmentStagingFailure: done.attachmentStagingFailure,
    discardPreparedChatGptTask: done.discardPreparedChatGptTask,
    discardPreparedReadonlyTask: done.discardPreparedReadonlyTask,
    withdrawGoReadonlyAdmission: done.withdrawGoReadonlyAdmission,
    readonlyAccountCurrent: done.readonlyAccountCurrent,
    selectedChatGptAttachmentPaths: done.selectedChatGptAttachmentPaths,
    clearConnectorVerificationReceipt: parts.clearConnectorVerificationReceipt,
    ownerComputerConsentDigest: parts.ownerComputerConsentDigest,
    clearAndConfirmOriginalConnectorVerificationReceipt:
      parts.clearAndConfirmOriginalConnectorVerificationReceipt,
    discoverWorkspaceGitMetadata: parts.discoverWorkspaceGitMetadata,
    SharedCodexProxyHost: parts.SharedCodexProxyHost,
    ReadCodexModelCatalogue: parts.ReadCodexModelCatalogue,
    PhysicalCodexHandoffAuthority: parts.PhysicalCodexHandoffAuthority,
    exactProject: parts.exactProject,
    DEV_MCP_PROOF_ALLOWED_PATH: parts.DEV_MCP_PROOF_ALLOWED_PATH,
    DEV_MCP_PROOF_DENIED_PATH: parts.DEV_MCP_PROOF_DENIED_PATH,
    readDevMcpProofPreparation: parts.readDevMcpProofPreparation,
    writeDevMcpProofPreparation: parts.writeDevMcpProofPreparation,
    createDevMcpProofFixture: parts.createDevMcpProofFixture,
    claimDevMcpProofAttempt: parts.claimDevMcpProofAttempt,
    readDevMcpProofReceipt: parts.readDevMcpProofReceipt,
  });

  return configurationHosts;
}
