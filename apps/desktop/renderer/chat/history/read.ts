import {
  ChatHistoryQuerySchema,
  ChatHistoryReplySchema,
  sameHistoryContext,
  type ChatHistoryContext,
  type ChatHistoryQuery,
  type ChatHistoryReply,
  type ChatHistorySend,
} from "../../../../../src/pkg/ipc/history";
import { immutable } from "../../../../../src/ui/renderer/freeze";
import type { ReadSession } from "../../kit/session";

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
  const query = ChatHistoryQuerySchema.parse({ kind: "result", offset, key });
  const asked = session.open();
  if (!asked) throw new Error("CHAT_HISTORY_UNAVAILABLE");
  const raw = await send({ context: asked.context, query });
  if (asked.superseded()) throw new Error("CHAT_HISTORY_STALE");
  const { context, value } = ChatHistoryReplySchema.parse(raw);
  if (
    !sameHistoryContext(context, asked.context) ||
    value.kind !== "result" ||
    value.entry.key.operationId !== key.operationId ||
    value.entry.key.backendGeneration !== key.backendGeneration
  )
    throw new Error("CHAT_HISTORY_CROSSED");
  return immutable({ context, value });
}
