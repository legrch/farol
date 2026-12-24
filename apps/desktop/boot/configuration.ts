import { app, shell } from "electron";
import { parseCoreArtifactDeclaration } from "../bridge/attested";
import { assembleConfiguration } from "../configuration/assembly";
import { supportHostFacts } from "../configuration/facts";
import type { AuthorityStep } from "./authority";
import { createSupportWithoutCore } from "../core/evidence";
import { coreArtifactRoot } from "../core/start";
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
  done: AuthorityStep &
    TaskStep &
    ServiceStep &
    NavigationStep &
    ChatStep &
    ViewStep &
    StatusStep,
) {
  const { cells, parts } = base;
  const {
    buildIdentity,
    runtimeEnvironment,
    activeDesktopIdentity,
    statePaths,
  } = base.environment;
  const configurationHosts = assembleConfiguration({
    connector: done.connectorHost,
    connectorState: cells.connector,
    desktopAuthority: done.desktopAuthority,
    authorityCommands: done.authorityCommands,
    recovery: cells.recovery,
    signIn: cells.signIn,
    env: process.env,
    configuration: cells.desk.configuration.get,
    desktopGoCore: cells.desk.goCore.get,
    compiledGoCore: () => base.declarations.compiledGoCore,
    supportWithoutCore: createSupportWithoutCore({
      compiledArtifact: base.declarations.compiledGoCore,
      compiledResources: base.declarations.compiledGoResources,
      build: buildIdentity,
      artifactRoot: () =>
        coreArtifactRoot({
          installedUpdates: done.installedUpdates,
          directory: base.directory,
          runtimeEnvironment,
        }),
    }),
    supportHostFacts: () =>
      supportHostFacts({
        // Electron's alone; process.release would name the kernel's instead.
        systemVersion: () => process.getSystemVersion?.(),
        // Without a declaration it throws, and the report names no engine.
        engine: () =>
          parseCoreArtifactDeclaration(base.declarations.compiledGoCore),
        update: () => done.installedUpdates.view,
        tunnel: () => cells.connector.runtime.get()?.lastKnown() ?? null,
        ends: done.recentEnds,
      }),
    window: cells.view.window.get,
    runtime: cells.run.ready.get,
    runtimeState: cells.run.state.get,
    section: cells.surface.section.get,
    shellOverlay: cells.surface.overlay.get,
    selectedTaskId: cells.surface.selectedTaskId.get,
    browserHomeSurfaceOpen: cells.surface.browserHomeOpen.get,
    setBrowserHomeSurfaceOpen: cells.surface.browserHomeOpen.set,
    chatGptRoute: cells.chat.route.get,
    chatGptE2eOrigin: cells.chat.e2eOrigin.get,
    operationLedger: done.operationLedger,
    preparedTasks: done.preparedTasks,
    retainedConversation: done.retainedConversation,
    goChatStartupProfile: cells.chat.startupProfile.get,
    directChatStart: cells.chat.directStart.get,
    setDirectChatStart: cells.chat.directStart.set,
    goReadonlyConversation: cells.chat.readonlyConversation.get,
    setGoReadonlyConversation: cells.chat.readonlyConversation.set,
    pendingChatGptReadonlyTask: cells.chatTask.readonlyTask.get,
    setPendingChatGptReadonlyTask: cells.chatTask.readonlyTask.set,
    pendingChatGptAttachmentTask: cells.chatTask.attachmentTask.get,
    setPendingChatGptAttachmentTask: cells.chatTask.attachmentTask.set,
    getPreviewedEdit: cells.work.edit.get,
    setPreviewedEdit: cells.work.edit.set,
    activeCodexAgentCheck: cells.agent.check.get,
    setActiveCodexAgentCheck: (check) => {
      cells.agent.check.set(check);
      void done.desktopFacts.changed();
    },
    activeProductAgentSession: cells.agent.session.get,
    modelLifecycle: cells.desk.modelLifecycle.get,
    summaryFenceRecovery: () => done.contextHost.recovery.get(),
    routeBRuntime: () => done.contextHost.routeB.get(),
    openExternal: (url) => shell.openExternal(url),
    tempPath: () => app.getPath("temp"),
    writeStderr: (text) => {
      process.stderr.write(text);
    },
    desktopAdmission: done.desktopAdmission,
    buildIdentity,
    runtimeEnvironment,
    activeDesktopIdentity,
    SIGN_IN_WINDOW_TITLE: base.environment.signInWindowTitle,
    directory: base.directory,
    statePaths,
    operationsStore: done.operationsStore,
    verificationWorkspaceAction: done.verificationWorkspaceAction,
    liveTaskRoutes: done.liveTaskRoutes,
    taskSurfaceFailures: cells.views.taskSurfaceFailures,
    hostCheckClients: cells.work.hostCheckClients,
    chatGptSignInBlocked: done.chatGptSignInBlocked,
    readonlyAccountCommands: done.readonlyAccountCommands,
    lostChat: done.lostChat,
    readonlyAccountConfirmations: done.readonlyAccountConfirmations,
    deepTestAcknowledgements: done.deepTestAcknowledgements,
    deepTestRequests: done.deepTestRequests,
    configurationFailure: base.configurationFailure,
    codexAgentOperationActive: done.codexAgentOperationActive,
    pendingProductAgentTaskId: done.pendingProductAgentTaskId,
    productAgentCapabilityAvailable: done.productAgentCapabilityAvailable,
    productTasksState: done.productTasksState,
    chatGptTaskAdmissionReady: base.chatGptTaskAdmissionReady,
    embeddedBrowserEnabled: base.embeddedBrowserEnabled,
    applyLayout: done.applyLayout,
    currentSurfaceLayout: done.currentSurfaceLayout,
    selectedWorkspace: done.selectedWorkspace,
    verifiedProductWorkspace: done.verifiedProductWorkspace,
    selectedWorkspaceFile: done.selectedWorkspaceFile,
    pickedWorkspaceFile: done.pickedWorkspaceFile,
    workspaceReadFailure: done.workspaceReadFailure,
    workspaceCommandFailure: done.workspaceCommandFailure,
    reverifyDiscoveredCandidate: done.reverifyDiscoveredCandidate,
    codexAgentCheckWorkspace: done.codexAgentCheckWorkspace,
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
    discardPreparedReadonlyTask: done.discardPreparedReadonlyTask,
    readonlyAccountCurrent: done.readonlyAccountCurrent,
    selectedChatGptAttachmentPaths: done.selectedChatGptAttachmentPaths,
    SharedCodexProxyHost: parts.SharedCodexProxyHost,
    ReadCodexModelCatalogue: parts.ReadCodexModelCatalogue,
    PhysicalCodexHandoffAuthority: parts.PhysicalCodexHandoffAuthority,
    exactProject: parts.exactProject,
    CodexNativeAgentHost: parts.CodexNativeAgentHost,
    PrivateAssignmentStore: parts.PrivateAssignmentStore,
  });

  return configurationHosts;
}
