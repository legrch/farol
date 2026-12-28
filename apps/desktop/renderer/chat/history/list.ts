import {
  ChatHistoryQuerySchema,
  ChatHistoryReplySchema,
  type ChatHistoryContext,
  type ChatHistoryReply,
  type ChatHistorySend,
} from "../../../../../src/pkg/ipc/history";
import { immutable } from "../../../../../src/ui/renderer/freeze";
import { ask } from "../../kit/ask";
import type { ReadSession } from "../../kit/session";
import { refusals } from "./refusals";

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
  const { context, value } = await ask(
    session,
    send,
    ChatHistoryQuerySchema.parse({ kind: "list", offset }),
    ChatHistoryReplySchema,
    refusals,
  );
  if (value.kind !== "page" || value.offset !== offset)
    throw new Error(refusals.crossed);
  return immutable({ context, value });
}
