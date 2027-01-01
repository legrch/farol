import type { ChatGptRoute } from "../chatgpt/route";
import type { RetainedAnswer } from "../engine/bridge/chat/retained";
import type { ChatTaskFinish, ChatTaskPage } from "../engine/bridge/wire";
import type { RetainedConversation } from "./history/retained";

export type ChatGptSessionFailureCode =
  | "CHATGPT_TASK_IN_PROGRESS"
  | "CHATGPT_CONVERSATION_STATE_FAILED"
  | "CHATGPT_CONVERSATION_REVIEW_REQUIRED";

export type ChatGptSessionPorts<Failure> = Readonly<{
  retainedConversation: Pick<
    RetainedConversation,
    "view" | "continuity" | "refusal" | "retain"
  >;
  chatGptRoute: () => Pick<ChatGptRoute, "currentConversationUrl"> | null;
  goReadonlyConversation: () => object | null;
  directChatStart: () => object | null;
  configurationFailure: (error: ChatGptSessionFailureCode) => Failure;
}>;

export function createChatGptSession<Failure>(
  ports: ChatGptSessionPorts<Failure>,
) {
  const {
    retainedConversation,
    chatGptRoute,
    goReadonlyConversation,
    directChatStart,
    configurationFailure,
  } = ports;

  function chatGptConversationState(): ReturnType<
    RetainedConversation["view"]
  > {
    return retainedConversation.view();
  }

  // A running or starting conversation is the desktop's to know and is answered
  // first; whether the record admits a task is Go's answer.
  function chatGptConversationAdmissionFailure(): Failure | null {
    if (goReadonlyConversation() || directChatStart())
      return configurationFailure("CHATGPT_TASK_IN_PROGRESS");
    const refusal = retainedConversation.refusal();
    return refusal === null ? null : configurationFailure(refusal);
  }

  function chatGptConversationContinuity(): ReturnType<
    RetainedConversation["continuity"]
  > {
    return retainedConversation.continuity();
  }

  // What the page of a finished task shows. One that cannot answer is gone.
  function shownPage(): ChatTaskPage {
    try {
      const route = chatGptRoute();
      const address = route?.currentConversationUrl() ?? null;
      return {
        routed: route !== null,
        ...(address === null ? {} : { address }),
      };
    } catch {
      return { routed: false };
    }
  }

  // Go decides what of it is kept and whether that succeeded. `finish` is the
  // one command that ends the task; it is given no page where the saved
  // conversation may not be changed any more.
  function retainChatGptConversation(
    outcome: ChatTaskFinish["state"],
    finish: (page: ChatTaskPage | null) => Promise<RetainedAnswer | null>,
  ): Promise<ReturnType<RetainedConversation["continuity"]>> {
    return retainedConversation.retain(outcome, (keep) =>
      finish(keep ? shownPage() : null),
    );
  }

  return {
    conversationState: chatGptConversationState,
    admissionFailure: chatGptConversationAdmissionFailure,
    continuity: chatGptConversationContinuity,
    retain: retainChatGptConversation,
  };
}
