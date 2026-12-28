// What a reply about the conversation leaves in the window: its next state, or
// an unknown outcome where it does not answer what was asked.
import type { ReadConversationView } from "../../../../../src/pkg/product-settings/conversation";
import type {
  ProductConfigurationCommand,
  ProductConfigurationEvidence,
} from "../../../../../src/pkg/product-settings/contract";
import { configurationEvidenceRevision } from "../../../../../src/ui/order";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import { unknown } from "../../kit/intent";
import type { Begin } from "../../kit/steps";
import { adoptReadConversation } from "./state";

/** The five commands whose replies feed the read-only conversation view. */
export type ReadConversationCommand = Extract<
  ProductConfigurationCommand,
  {
    kind:
      | "chatgpt.submit-readonly-task"
      | "chatgpt.start-conversation"
      | "chatgpt.observe-readonly-conversation"
      | "chatgpt.ack-readonly-conversation"
      | "chatgpt.follow-readonly-conversation";
  }
>;

/** The input `adoptReadConversation` takes; this module only builds it. */
export type ReadConversationInput = Readonly<{
  action: "start" | "typed-start" | "progress" | "ack" | "follow";
  sessionId?: string;
  operationId: string;
  handleId?: string;
  cursor?: string;
  resultId?: string;
  buildId: string;
  revision: number;
}>;

/**
 * The adoption a conversation reply is eligible for, or null. An independent
 * refresh may win configuration snapshot ordering, so correlation uses the
 * exact current revision, build and retained owner, never the older snapshot.
 * A start must find the very preview it was sent from, by reference.
 */
export function readConversationAdoption(
  command: ReadConversationCommand,
  value: ProductConfigurationEvidence | undefined,
  before: WindowSnapshot,
  current: WindowSnapshot,
  revision: number | null,
): Readonly<{
  view: ReadConversationView;
  input: ReadConversationInput;
}> | null {
  const start = command.kind === "chatgpt.submit-readonly-task";
  const typedStart = command.kind === "chatgpt.start-conversation";
  const inspected = before.directChatPreview;
  const exactTypedStart =
    typedStart &&
    inspected &&
    inspected.value.operationId === command.operationId &&
    inspected.value.confirmationId === command.confirmationId &&
    inspected.buildId === before.buildId &&
    inspected.revision === revision &&
    current.directChatPreview === inspected;
  const first = before.readPreview;
  const exactStart =
    start &&
    first &&
    first.value.operationId === command.operationId &&
    first.value.account?.state === "approved" &&
    first.buildId === before.buildId &&
    first.revision === revision &&
    current.readPreview === first;
  if (
    value?.kind !== "chatgpt.readonly-conversation" ||
    current.status !== "current" ||
    !before.buildId ||
    before.buildId !== current.buildId ||
    revision === null ||
    (start && !exactStart) ||
    (typedStart && !exactTypedStart) ||
    before.readConversation !== current.readConversation
  )
    return null;
  return {
    view: value,
    input: {
      action: typedStart
        ? "typed-start"
        : start
          ? "start"
          : command.kind === "chatgpt.observe-readonly-conversation"
            ? "progress"
            : command.kind === "chatgpt.ack-readonly-conversation"
              ? "ack"
              : "follow",
      operationId: command.operationId,
      ...(typedStart && inspected
        ? { sessionId: inspected.value.sessionId }
        : {}),
      ...("handleId" in command ? { handleId: command.handleId } : {}),
      ...("cursor" in command ? { cursor: command.cursor } : {}),
      ...("resultId" in command ? { resultId: command.resultId } : {}),
      buildId: before.buildId,
      revision,
    },
  };
}

export const converse: Begin<ReadConversationCommand> = (
  command,
  intention,
) => ({
  adopt({ before, now, outcome, evidence }) {
    // An independent refresh may win configuration snapshot ordering.
    // Conversation correlation still uses the exact current revision,
    // build and retained owner; do not adopt the older snapshot.
    const revision = now.configuration
      ? configurationEvidenceRevision(
          now.configuration,
          outcome.result.snapshot,
          true,
        )
      : null;
    const adoption = readConversationAdoption(
      command,
      evidence,
      before,
      now,
      revision,
    );
    const next = adoption
      ? adoptReadConversation(
          before.readConversation,
          adoption.view,
          adoption.input,
        )
      : null;
    return next
      ? { change: { readConversation: next } }
      : { ends: unknown(intention, "READ_CONVERSATION_UNCONFIRMED") };
  },
});
