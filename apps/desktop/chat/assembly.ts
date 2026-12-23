import type { ChatGptTaskJournalResult } from "../../../src/apps/desktop/chatgpt/record";
import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import type { ChatComputerAdmissionResponse } from "../bridge/wire";
import type {
  PendingChatGptAttachmentTask,
  PendingChatGptReadonlyTask,
} from "../configuration/chatgpt";
import type { chatTaskCells, recoveryCells } from "../host/state";
import type { LedgerOutcome } from "./ledger";
import {
  createReadonlyHost,
  type ReadonlyDiscard,
  type ReadonlyHostPorts,
} from "./readonly";
import { createChatGptSession, type ChatGptSessionPorts } from "./session";

// The retained ChatGPT conversation and the pending read-only task: the two
// hosts over them, each built once on first use. Main lends its own owners and
// takes back the functions its other code calls.

type SessionPorts = ChatGptSessionPorts<ProductConfigurationResult>;

export type ChatAssemblyPorts = Pick<
  SessionPorts,
  | "chatGptRoute"
  | "goReadonlyConversation"
  | "directChatStart"
  | "window"
  | "activeDesktopIdentity"
  | "buildIdentity"
  | "configurationFailure"
  | "showOpenDialog"
  | "env"
> &
  Pick<
    ReadonlyHostPorts,
    | "goChatStartupProfile"
    | "desktopGoCore"
    | "readonlyAccountConfirmations"
    | "readonlyDiscardAttempts"
  > &
  Pick<SessionPorts, "operationLedger"> &
  Readonly<{
    recovery: ReturnType<typeof recoveryCells>;
    chatTask: ReturnType<typeof chatTaskCells>;
  }>;

export function assembleChatTasks(ports: ChatAssemblyPorts) {
  const { recovery, chatTask } = ports;

  function chatGptSession() {
    return (chatGptSessionCache ??=
      createChatGptSession<ProductConfigurationResult>({
        chatGptConversationStore: recovery.conversationStore.get,
        setChatGptConversationStore: recovery.conversationStore.set,
        chatGptConversation: recovery.conversation.get,
        setChatGptConversation: recovery.conversation.set,
        chatGptRoute: ports.chatGptRoute,
        goReadonlyConversation: ports.goReadonlyConversation,
        directChatStart: ports.directChatStart,
        operationLedger: ports.operationLedger,
        window: ports.window,
        activeDesktopIdentity: ports.activeDesktopIdentity,
        buildIdentity: ports.buildIdentity,
        configurationFailure: ports.configurationFailure,
        showOpenDialog: ports.showOpenDialog,
        env: ports.env,
      }));
  }
  let chatGptSessionCache: ReturnType<
    typeof createChatGptSession<ProductConfigurationResult>
  > | null = null;

  function readonlyHost() {
    return (readonlyHostCache ??= createReadonlyHost({
      goChatStartupProfile: ports.goChatStartupProfile,
      desktopGoCore: ports.desktopGoCore,
      readonlyAccountConfirmations: ports.readonlyAccountConfirmations,
      readonlyDiscardAttempts: ports.readonlyDiscardAttempts,
      pendingChatGptReadonlyTask: chatTask.readonlyTask.get,
      setPendingChatGptReadonlyTask: chatTask.readonlyTask.set,
      discardPreparedChatGptTask,
    }));
  }
  let readonlyHostCache: ReturnType<typeof createReadonlyHost> | null = null;

  function discardPreparedChatGptTask(
    operationId: string,
  ): Promise<LedgerOutcome> {
    return chatGptSession().discardPrepared(operationId);
  }

  return {
    chatGptConversationState():
      "new" | "retained" | "review_required" | "unavailable" {
      return chatGptSession().conversationState();
    },
    chatGptConversationAdmissionFailure(): ProductConfigurationResult | null {
      return chatGptSession().admissionFailure();
    },
    chatGptConversationContinuity():
      "retained" | "not_observed" | "review_required" | "unavailable" {
      return chatGptSession().continuity();
    },
    chatGptAppPreSubmitObservation(code: string | null) {
      return chatGptSession().preSubmitObservation(code);
    },
    retainChatGptConversation(
      operationId: string,
      taskState:
        | "completed"
        | "not_authenticated"
        | "failed_before_submit"
        | "outcome_unknown",
    ): Promise<
      "retained" | "not_observed" | "review_required" | "unavailable"
    > {
      return chatGptSession().retain(operationId, taskState);
    },
    chatGptJournalObservation(result: ChatGptTaskJournalResult) {
      return chatGptSession().journalObservation(result);
    },
    discardPreparedChatGptTask,
    withdrawGoReadonlyAdmission(
      admission: ChatComputerAdmissionResponse | undefined,
    ): Promise<boolean> {
      return readonlyHost().withdrawGoReadonlyAdmission(admission);
    },
    discardPreparedReadonlyTask(
      pending: PendingChatGptReadonlyTask,
    ): Promise<ReadonlyDiscard> {
      return readonlyHost().discardPreparedReadonlyTask(pending);
    },
    chatGptReadonlyTaskPreview(
      pending: PendingChatGptReadonlyTask,
    ): Readonly<Record<string, unknown>> {
      return readonlyHost().chatGptReadonlyTaskPreview(pending);
    },
    chatGptAttachmentTaskPreview(
      pending: PendingChatGptAttachmentTask,
    ): Readonly<Record<string, unknown>> {
      return readonlyHost().chatGptAttachmentTaskPreview(pending);
    },
    selectedChatGptAttachmentPaths(): Promise<
      readonly string[] | "cancelled" | "invalid"
    > {
      return chatGptSession().selectedAttachmentPaths();
    },
    attachmentStagingFailure(error: unknown): ProductConfigurationResult {
      return chatGptSession().attachmentStagingFailure(error);
    },
  };
}
