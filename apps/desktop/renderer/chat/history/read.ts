import {
  ChatHistoryQuerySchema,
  ChatHistoryReplySchema,
  type ChatHistoryContext,
  type ChatHistoryQuery,
  type ChatHistoryReply,
  type ChatHistorySend,
} from "../../../../../src/pkg/ipc/history";
import { immutable } from "../../../../../src/ui/renderer/freeze";
import { ask } from "../../kit/ask";
import type { ReadSession } from "../../kit/session";
import { refusals } from "./refusals";

export type HistoryKey = Extract<ChatHistoryQuery, { kind: "result" }>["key"];
export type HistoryAnswer = Readonly<{
  context: ChatHistoryContext;
  value: Extract<ChatHistoryReply["value"], { kind: "result" }>;
}>;

/** Asks for the text of one saved answer of the page at `offset`. */
export async function read(
  session: ReadSession,
  send: ChatHistorySend,
  offset: number,
  key: HistoryKey,
): Promise<HistoryAnswer> {
  // The answer is judged by what was asked, whatever becomes of the caller's key.
  const { operationId, backendGeneration } = key;
  const { context, value } = await ask(
    session,
    send,
    ChatHistoryQuerySchema.parse({ kind: "result", offset, key }),
    ChatHistoryReplySchema,
    refusals,
  );
  if (
    value.kind !== "result" ||
    value.entry.key.operationId !== operationId ||
    value.entry.key.backendGeneration !== backendGeneration
  )
    throw new Error(refusals.crossed);
  return immutable({ context, value });
}
