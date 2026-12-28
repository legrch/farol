// The account preview that an inspection of the direct chat earns.
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { unknown } from "../../kit/intent";
import type { Answer, Begin, Command, Step } from "../../kit/steps";

/** The direct chat account preview a `chatgpt.inspect-chat-account` earns. */
export function directChatPreviewReceipt(
  command: Command<"chatgpt.inspect-chat-account">,
  intention: string,
  value: Answer["evidence"],
  before: WindowSnapshot,
  current: WindowSnapshot,
  revision: number | null,
): Step {
  if (
    revision === null ||
    before.configuration?.status !== "ready" ||
    revision !== before.configuration.settings.revision ||
    !before.buildId ||
    before.buildId !== current.buildId ||
    current.status !== "current" ||
    current.directChatPreview !== null ||
    before.readConversation !== null ||
    value?.kind !== "chatgpt.chat-account-preview" ||
    value.operationId !== command.operationId
  )
    return { ends: unknown(intention, "CHAT_ACCOUNT_UNCONFIRMED") };
  return {
    change: {
      directChatPreview: {
        intention,
        buildId: before.buildId,
        revision,
        value,
      },
    },
  };
}

export const inspectAccount: Begin<Command<"chatgpt.inspect-chat-account">> = (
  command,
  intention,
) => ({
  adopt: ({ evidence, before, now, revision }) =>
    directChatPreviewReceipt(
      command,
      intention,
      evidence,
      before,
      now,
      revision,
    ),
});
