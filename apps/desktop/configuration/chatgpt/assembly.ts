import { captureChatStartupProfile } from "../../chat/startup/startup";
import { AccountObservationConfirmation } from "../../chat/account/confirmation";
import { ReadAccountConfirmation } from "../../chat/account/verification";
import { ReadConversationClient } from "../../bridge/chat/conversation";
import { selectedConnectorApp } from "../../ipc/configuration/selected";
import { createConfigurationChatgpt } from "../chatgpt";
import { createConfigurationDeep } from "./deep";
import type { ConfigurationAssemblyPorts } from "../composition";
import type { ConfigurationDeepPorts } from "./deep";
import type { ConfigurationChatgptPorts } from "../chatgpt";

export function assembleChatgpt(
  ports: ConfigurationAssemblyPorts,
  shared: Pick<
    ConfigurationAssemblyPorts,
    | "configuration"
    | "configurationFailure"
    | "desktopGoCore"
    | "desktopAdmission"
    | "recovery"
    | "signIn"
  > &
    Pick<
      ConfigurationDeepPorts,
      "secureMcpConnectorRuntime" | "connectorStartInFlight"
    > & {
      connectorServing: () => boolean;
      workspaceFiles: () => Pick<
        ConfigurationChatgptPorts,
        "selectedWorkspaceFile" | "workspaceReadFailure"
      >;
    },
) {
  const {
    configuration,
    configurationFailure,
    desktopGoCore,
    desktopAdmission,
    recovery,
    signIn,
    secureMcpConnectorRuntime,
    connectorStartInFlight,
    connectorServing,
    workspaceFiles,
  } = shared;
  function configurationDeep() {
    return (configurationDeepCache ??= createConfigurationDeep({
      authority: ports.desktopAuthority,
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
      recoverableChatGptTask: recovery.task.get,
      connectorStartInFlight,
      desktopAdmission,
      operationLedger: ports.operationLedger,
      configurationFailure,
      directChatStart: ports.directChatStart,
      goReadonlyConversation: ports.goReadonlyConversation,
      currentSurfaceLayout: ports.currentSurfaceLayout,
      selectedConnectorApp,
    }));
  }
  let configurationDeepCache: ReturnType<
    typeof createConfigurationDeep
  > | null = null;

  function configurationChatgpt() {
    return (configurationChatgptCache ??= createConfigurationChatgpt({
      configuration,
      chatGptRoute: ports.chatGptRoute,
      connectorServing,
      chatGptE2eOrigin: ports.chatGptE2eOrigin,
      desktopGoCore,
      goChatStartupProfile: ports.goChatStartupProfile,
      directChatStart: ports.directChatStart,
      setDirectChatStart: ports.setDirectChatStart,
      goReadonlyConversation: ports.goReadonlyConversation,
      setGoReadonlyConversation: ports.setGoReadonlyConversation,
      pendingChatGptReadonlyTask: ports.pendingChatGptReadonlyTask,
      setPendingChatGptReadonlyTask: ports.setPendingChatGptReadonlyTask,
      recoverableChatGptTask: recovery.task.get,
      setRecoverableChatGptTask: recovery.task.set,
      recoverableChatGptObservationPersisted: recovery.observationPersisted.get,
      setRecoverableChatGptObservationPersisted:
        recovery.observationPersisted.set,
      retainedConversation: ports.retainedConversation,
      operationLedger: ports.operationLedger,
      preparedTasks: ports.preparedTasks,
      chatGptSignInGeneration: signIn.generation.get,
      setChatGptSignInGeneration: signIn.generation.set,
      chatGptSignInOpenGeneration: signIn.openGeneration.get,
      setChatGptSignInOpenGeneration: signIn.openGeneration.set,
      setChatGptSignInOutcome: signIn.outcome.set,
      selectedTaskId: ports.selectedTaskId,
      browserHomeSurfaceOpen: ports.browserHomeSurfaceOpen,
      setBrowserHomeSurfaceOpen: ports.setBrowserHomeSurfaceOpen,
      setSetupSignInCheck: signIn.check.set,
      desktopAdmission,
      chatGptSignInBlocked: ports.chatGptSignInBlocked,
      liveTaskRoutes: ports.liveTaskRoutes,
      readonlyAccountConfirmations: ports.readonlyAccountConfirmations,
      buildIdentity: ports.buildIdentity,
      activeDesktopIdentity: ports.activeDesktopIdentity,
      runtimeEnvironment: ports.runtimeEnvironment,
      SIGN_IN_WINDOW_TITLE: ports.SIGN_IN_WINDOW_TITLE,
      configurationFailure,
      embeddedBrowserEnabled: ports.embeddedBrowserEnabled,
      applyLayout: ports.applyLayout,
      chatGptConversationContinuity: ports.chatGptConversationContinuity,
      chatGptConversationAdmissionFailure:
        ports.chatGptConversationAdmissionFailure,
      retainChatGptConversation: ports.retainChatGptConversation,
      chatGptJournalObservation: ports.chatGptJournalObservation,
      chatGptReadonlyTaskPreview: ports.chatGptReadonlyTaskPreview,
      discardPreparedReadonlyTask: ports.discardPreparedReadonlyTask,
      readonlyAccountCurrent: ports.readonlyAccountCurrent,
      ...workspaceFiles(),
      captureChatStartupProfile,
      ReadConversationClient,
      AccountObservationConfirmation,
      ReadAccountConfirmation,
    }));
  }
  let configurationChatgptCache: ReturnType<
    typeof createConfigurationChatgpt
  > | null = null;

  return { configurationDeep, configurationChatgpt };
}
