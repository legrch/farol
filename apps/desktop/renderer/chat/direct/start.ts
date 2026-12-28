import { ReadConversationPromptSchema } from "../../../../../src/pkg/product-settings/conversation";
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { conversationDraftKey } from "../conversation/draft";
import type { Outcome } from "../conversation/model";
import { currentPreview, fenced, startIntention } from "./model";

/**
 * Sends the first message once, under the checked account. An applied send
 * clears only the submitted edit and moves a newer one to the conversation.
 */
export async function start(
  facade: RendererFacade,
  key: string,
  composing: () => boolean,
  sending: () => void,
): Promise<Outcome> {
  const drafts = facade.conversationDraft;
  const before = facade.getSnapshot();
  const p = currentPreview(before);
  const submitted = drafts.read(key);
  const intention = p ? startIntention(p.value.operationId) : "";
  if (
    fenced(before) ||
    !p ||
    before.intents[intention] ||
    !ReadConversationPromptSchema.safeParse(submitted.text).success
  )
    return { kind: "skipped" };
  sending();
  try {
    const result = await facade.configure(
      {
        kind: "chatgpt.start-conversation",
        operationId: p.value.operationId,
        confirmationId: p.value.confirmationId,
        prompt: submitted.text,
      },
      intention,
    );
    if (result.state === "applied") {
      if (!composing()) drafts.clearSubmitted(key, submitted.edit);
      const conversation = facade.getSnapshot().readConversation;
      const nextKey =
        conversation?.origin === "typed" &&
        conversation.operationId === p.value.operationId
          ? conversationDraftKey(conversation.turns.at(-1)?.view ?? null)
          : null;
      if (nextKey) drafts.rebind(key, nextKey);
    }
    return { kind: "answered", result };
  } catch {
    return { kind: "lost" };
  }
}
