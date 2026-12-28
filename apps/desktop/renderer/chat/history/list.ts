import {
  ChatHistoryQuerySchema,
  ChatHistoryReplySchema,
  sameHistoryContext,
  type ChatHistoryContext,
  type ChatHistoryReply,
  type ChatHistorySend,
} from "../../../../../src/pkg/ipc/history";
import { immutable } from "../../../../../src/ui/renderer/freeze";
import type { ReadSession } from "../../kit/session";

export type HistoryPage = Readonly<{
  context: ChatHistoryContext;
  value: Extract<ChatHistoryReply["value"], { kind: "page" }>;
}>;

/** Asks for the page of saved answers that starts at `offset`. */
export async function list(
  session: ReadSession,
  send: ChatHistorySend,
  offset: number,
): Promise<HistoryPage> {
  const query = ChatHistoryQuerySchema.parse({ kind: "list", offset });
  const asked = session.open();
  if (!asked) throw new Error("CHAT_HISTORY_UNAVAILABLE");
  const raw = await send({ context: asked.context, query });
  if (asked.superseded()) throw new Error("CHAT_HISTORY_STALE");
  const { context, value } = ChatHistoryReplySchema.parse(raw);
  if (
    !sameHistoryContext(context, asked.context) ||
    value.kind !== "page" ||
    value.offset !== offset
  )
    throw new Error("CHAT_HISTORY_CROSSED");
  return immutable({ context, value });
}
