import { canonicalChatGptConversationUrl } from "../../../src/apps/desktop/chatgpt-page-policy";
import {
  PrivateChatGptConversationStore,
  type ChatGptConversationRecord,
} from "../../../src/apps/desktop/chatgpt-conversation-store";
import {
  PrivateChatGptTaskJournal,
  type ChatGptTaskJournalRecord,
  type ChatGptTaskJournalResult,
} from "../../../src/apps/desktop/chatgpt-task-journal";
import type { PrivateConnectorKeyStore } from "../../../src/apps/desktop/connector-key-store";
import { recoverDeepTestAttempts } from "../../../src/apps/desktop/deep-test-recovery";
import { runDesktopStartupBoundary } from "../../../src/apps/desktop/desktop-startup-failure";
import { journalUnderPromotionLease } from "../../../src/apps/desktop/chatgpt-journal-lease";
import type { ProductConfigurationService } from "../../../src/apps/desktop/product-configuration";
import {
  publishDeepTests,
  recoverChatGptConversation,
  recoverChatGptTaskJournal,
  recoverDeepTests,
} from "../chat/recover";
import { startupRouteOptions } from "../chat/route";
import { settleConnectorCredential } from "../connector/credential";
import type { DesktopBase } from "./base";
import type { DesktopSteps } from "./steps";
import type { Admission } from "./steps";

// What the previous run left is read back before the retained ChatGPT route
// opens, and the task and context owners start over it.

export async function recoverChat(
  base: DesktopBase,
  done: DesktopSteps,
  admission: Admission,
  configuration: ProductConfigurationService,
  credentialStore: PrivateConnectorKeyStore,
  proceed: () => void,
): Promise<void> {
  const { cells } = base;
  const { runtimeEnvironment, statePaths } = base.environment;
  const { freshStartup } = admission;
  const chatGptUrl = cells.chat.homeUrl.get();
  const e2eChatGptOrigin = cells.chat.e2eOrigin.get();
  await settleConnectorCredential({
    store: credentialStore,
    configuration,
    forgetStore: () => cells.connector.credentialStore.set(null),
  });
  proceed();
  await recoverChatGptTaskJournal<
    PrivateChatGptTaskJournal,
    ChatGptTaskJournalRecord,
    ChatGptTaskJournalResult
  >({
    freshStartup,
    create: () =>
      new PrivateChatGptTaskJournal({
        root: statePaths().chatGptTaskJournal,
      }),
    recordObservation: (result) =>
      configuration.recordChatGptObservation(
        done.chatGptJournalObservation(result),
      ),
    setJournal: cells.chatTask.journal.set,
    setRecoverableTask: cells.recovery.task.set,
    setObservationPersisted: cells.recovery.observationPersisted.set,
  });
  proceed();
  const deepTests = await recoverDeepTests(() =>
    recoverDeepTestAttempts(statePaths().state, (work) =>
      journalUnderPromotionLease(done.liveTaskRegistry, work),
    ),
  );
  publishDeepTests(deepTests, {
    setTests: cells.recovery.deepTests.set,
    setReady: cells.recovery.deepTestsReady.set,
  });
  proceed();
  const retainedConversation = await recoverChatGptConversation<
    PrivateChatGptConversationStore,
    ChatGptConversationRecord
  >({
    create: () =>
      new PrivateChatGptConversationStore({
        root: statePaths().chatGptConversation,
      }),
    canonicalUrl: (url) =>
      canonicalChatGptConversationUrl(url, e2eChatGptOrigin),
    setStore: cells.recovery.conversationStore.set,
    setConversation: cells.recovery.conversation.set,
  });
  proceed();
  const chatGptInitialUrl = retainedConversation.retainedUrl ?? chatGptUrl;
  cells.chat.route.set(
    done.createManagedChatGptRoute(
      startupRouteOptions({
        homeUrl: chatGptUrl,
        initialUrl: chatGptInitialUrl,
        e2eOrigin: e2eChatGptOrigin,
        e2eLane: process.env.FAROL_E2E === "1",
        environment: runtimeEnvironment,
        window: cells.view.window.get,
        presentation: done.chatGptWindowPresentationOption,
        embedded: base.embeddedBrowserEnabled,
        signInSurfaceFactory: done.signInChatGptSurfaceFactory,
        signInOutcome: cells.signIn.outcome,
        openGeneration: cells.signIn.openGeneration,
        recordSignInOutcome: done.recordChatGptSignInOutcome,
        blocked: done.chatGptSignInBlocked,
        applyLayout: done.applyLayout,
        writeError: (line) => console.error(line),
      }),
    ),
  );
  await runDesktopStartupBoundary("task-state", async () => {
    await done.initializeLiveTaskState();
    proceed();
    await done.recoverProductAgentExpiry();
  });
  proceed();
  await runDesktopStartupBoundary("context", async () => {
    await done.contextHost.initializeCodexContextController();
    proceed();
    await done.contextHost.reconcileContextAfterRestart();
    proceed();
    await done.bridge.initializeCallerRelay();
    proceed();
    await done.bridge.initializeSavedChatBridge();
    proceed();
    await done.contextHost.initializeRouteBRuntime();
  });
}
