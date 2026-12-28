import type { ZodType } from "zod";
import {
  sameHistoryContext,
  type ChatHistoryContext,
} from "../../../../src/pkg/ipc/history";
import type { ReadSession } from "./session";

/** The codes of a read that brought no answer. */
export type Refusals = Readonly<{
  unavailable: string;
  stale: string;
  crossed: string;
}>;

/**
 * Asks the session one question, once. Nothing is sent where no read is
 * available. An answer the session has moved past is stale, and one given in
 * another context is crossed; what it says the caller still has to judge.
 */
export async function ask<
  Query,
  Reply extends { readonly context: ChatHistoryContext },
>(
  session: ReadSession,
  send: (
    request: Readonly<{ context: ChatHistoryContext; query: Query }>,
  ) => Promise<unknown>,
  query: Query,
  replies: ZodType<Reply>,
  refusals: Refusals,
): Promise<Reply> {
  const asked = session.open();
  if (!asked) throw new Error(refusals.unavailable);
  const raw = await send({ context: asked.context, query });
  if (asked.superseded()) throw new Error(refusals.stale);
  const reply = replies.parse(raw);
  if (!sameHistoryContext(reply.context, asked.context))
    throw new Error(refusals.crossed);
  return reply;
}
