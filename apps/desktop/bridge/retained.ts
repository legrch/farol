import type { Client } from "./client.ts";
import { askOnce, type LedgerAnswer } from "./operation.ts";
import type { ChatSaved, ChatSavedRetain, Json } from "./wire.ts";

/** One call's answer, in the ledger's three kinds. */
export type RetainedAnswer = LedgerAnswer<ChatSaved>;

/**
 * The desktop's client of Go's saved ChatGPT conversation. It keeps nothing:
 * every call is sent once and its answer classified. No call says where the
 * record is kept.
 */
export class RetainedConversationBridge {
  constructor(
    private readonly client: Pick<Client, "request" | "verifiedContext">,
  ) {}

  /** `fixtureOrigin` is the loopback page of an end-to-end test, or null. */
  recover(fixtureOrigin: string | null): Promise<RetainedAnswer> {
    return this.send(
      "recover",
      "ChatSavedRecover",
      fixtureOrigin === null ? {} : { fixtureOrigin },
    );
  }

  retain(body: ChatSavedRetain): Promise<RetainedAnswer> {
    return this.send("retain", "ChatSavedRetain", { ...body });
  }

  remove(): Promise<RetainedAnswer> {
    return this.send("remove", "Empty", {});
  }

  private send(
    name: string,
    shape: string,
    body: Json,
  ): Promise<RetainedAnswer> {
    return askOnce(this.client, {
      method: `chat.conversation.${name}`,
      shape,
      body,
      answerShape: "ChatSaved",
      parse: (data) => data as ChatSaved,
      effect: true,
      failed: "CHATGPT_CONVERSATION_STATE_FAILED",
    });
  }
}
