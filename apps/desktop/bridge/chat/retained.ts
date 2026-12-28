import type { Client } from "../client.ts";
import { askOnce, type LedgerAnswer } from "./operation.ts";
import type { ChatSaved, Json } from "../wire.ts";

/** One call's answer, in the ledger's three kinds. */
export type RetainedAnswer = LedgerAnswer<ChatSaved>;

/**
 * The desktop's client of Go's saved ChatGPT conversation. It keeps nothing:
 * every call is sent once and its answer classified. No call says where the
 * record is kept. What a finished task leaves goes with that task: see
 * bridge/chat/prepared.ts.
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

  remove(): Promise<RetainedAnswer> {
    return this.send("remove", "Empty", {});
  }

  private send(
    name: "recover" | "remove",
    shape: string,
    body: Json,
  ): Promise<RetainedAnswer> {
    return askOnce(this.client, {
      method: `chat.conversation.${name}`,
      shape,
      body,
      answerShape: "ChatSaved",
      parse: (data) => coherent(name, data as ChatSaved),
      effect: true,
      failed: "CHATGPT_CONVERSATION_STATE_FAILED",
    });
  }
}

// An answer that contradicts itself or its call proves nothing: it is taken as
// unknown.
export function coherent(
  call: "recover" | "retain" | "remove",
  answer: ChatSaved,
): ChatSaved | null {
  const { view, continuity, refusal, address, dismissed, setAside } = answer;
  const refused =
    view === "unavailable"
      ? "CHATGPT_CONVERSATION_STATE_FAILED"
      : view === "review_required"
        ? "CHATGPT_CONVERSATION_REVIEW_REQUIRED"
        : undefined;
  // Only a task whose page was gone reports something else than the view.
  const told =
    continuity === (view === "new" ? "not_observed" : view) ||
    (call === "retain" && continuity === "unavailable");
  if (refusal !== refused || !told) return null;
  if (call === "remove" && view !== "new") return null;
  if (call !== "remove" && dismissed !== undefined) return null;
  if (call !== "recover" && setAside !== undefined) return null;
  return (address !== undefined) === (call === "recover" && view === "retained")
    ? answer
    : null;
}
