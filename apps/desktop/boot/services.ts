import { dialog, powerMonitor } from "electron";
import { ChatGptSignInBlockLedger } from "../chatgpt/profile/signin";
import { engineDown } from "../ipc/shell/runtime";
import { createOperationLedger } from "../chat/task/ledger";
import { createPreparedTasks } from "../chat/task/prepared";
import { createRetainedConversation } from "../chat/history/retained";
import { assembleConnector } from "../connector/assembly";
import { DesktopAdmission } from "../host/admission";
import type { AuthorityStep } from "./authority";
import type { DesktopBase } from "./base";
import type { ShellStep } from "./shell";
import type { TaskStep } from "./tasks";

// Admission and the connector. Nothing here starts;
// each reads later owners when it runs.

export function composeServices(
  base: DesktopBase,
  done: AuthorityStep & TaskStep & ShellStep,
) {
  const { cells } = base;
  const { buildIdentity, runtimeEnvironment, isolatedE2EHome } =
    base.environment;
  // Go's ledger of ChatGPT operations, over whichever core is there.
  const operationLedger = createOperationLedger(
    () => cells.desk.goCore.get()?.operations ?? null,
    base.environment.activeDesktopIdentity.chatGptPartition,
  );
  // Go's prepared ChatGPT task; its removal of old copies is what Quit waits for.
  const preparedTasks = createPreparedTasks(
    () => cells.desk.goCore.get()?.preparedTasks ?? null,
    cells.chatTask.stagingCleanups,
    () => cells.chatTask.readonlyTask.get()?.operationId,
  );
  // Go's saved conversation, as it last answered it.
  const retainedConversation = createRetainedConversation(
    () => cells.desk.goCore.get()?.retainedConversation ?? null,
    () => base.pageNotice.conversationSetAside(),
    () => base.pageNotice.conversationUnread(),
  );
  // Pending owners are read lazily; construction does not observe later state.
  const desktopAdmission = new DesktopAdmission(
    {
      engineDown: () => engineDown(cells.run.engine.get()),
    },
    done.desktopFacts,
    () => cells.desk.goCore.get()?.hurry() ?? (() => undefined),
  );
  // The connector host; see apps/desktop/connector/assembly. Supervision is
  // built here, where its status tracker always was, and reads each owner below
  // when a predicate runs.
  const connectorHost = assembleConnector({
    state: cells.connector,
    configuration: cells.desk.configuration.get,
    desktopGoCore: cells.desk.goCore.get,
    window: cells.view.window.get,
    selectedTaskId: cells.surface.selectedTaskId.get,
    chatGptRoute: cells.chat.route.get,
    liveTaskRoutes: () => done.liveTaskRoutes,
    powerMonitor: () => powerMonitor,
    desktopAdmission,
    buildIdentity,
    runtimeEnvironment,
    isolatedE2EHome,
    operationsStore: done.operationsStore,
    configurationFailure: base.configurationFailure,
    embeddedBrowserEnabled: base.embeddedBrowserEnabled,
    chatGptTaskAdmissionReady: base.chatGptTaskAdmissionReady,
    showMessageBox: (owner, options) => dialog.showMessageBox(owner, options),
  });

  // The most recent content-free block the sign-in surface reported (host,
  // permission name, or load-failure code only — see
  // `ChatGptSignInBlockedDiagnostic`). The ledger starts every sign-in attempt
  // clean, so a stale block from a previous attempt is never shown as current
  // (UX34-07); the rule itself is unit-tested with the ledger.
  const chatGptSignInBlocked = new ChatGptSignInBlockLedger();
  return {
    desktopAdmission,
    connectorHost,

    chatGptSignInBlocked,
    operationLedger,
    preparedTasks,
    retainedConversation,
  };
}

export type ServiceStep = ReturnType<typeof composeServices>;
