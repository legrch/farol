import type { ChatGptTaskJournalResult } from "../../../src/apps/desktop/chatgpt/record";
import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import type { PendingChatGptReadonlyTask } from "../configuration/chatgpt";
import type { chatTaskCells } from "../host/state";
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
  | "activeDesktopIdentity"
  | "buildIdentity"
  | "configurationFailure"
> &
  Pick<
    ReadonlyHostPorts,
    | "goChatStartupProfile"
    | "desktopGoCore"
    | "readonlyAccountConfirmations"
    | "readonlyDiscardAttempts"
  > &
  Pick<SessionPorts, "retainedConversation"> &
  Readonly<{
    chatTask: ReturnType<typeof chatTaskCells>;
  }>;

export function assembleChatTasks(ports: ChatAssemblyPorts) {
  const { chatTask } = ports;

  function chatGptSession() {
    return (chatGptSessionCache ??=
      createChatGptSession<ProductConfigurationResult>({
        retainedConversation: ports.retainedConversation,
        chatGptRoute: ports.chatGptRoute,
        goReadonlyConversation: ports.goReadonlyConversation,
        directChatStart: ports.directChatStart,
        activeDesktopIdentity: ports.activeDesktopIdentity,
        buildIdentity: ports.buildIdentity,
        configurationFailure: ports.configurationFailure,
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
    }));
  }
  let readonlyHostCache: ReturnType<typeof createReadonlyHost> | null = null;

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
    retainChatGptConversation(
      ...task: Parameters<ReturnType<typeof chatGptSession>["retain"]>
    ): ReturnType<ReturnType<typeof chatGptSession>["retain"]> {
      return chatGptSession().retain(...task);
    },
    chatGptJournalObservation(result: ChatGptTaskJournalResult) {
      return chatGptSession().journalObservation(result);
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
  };
}
