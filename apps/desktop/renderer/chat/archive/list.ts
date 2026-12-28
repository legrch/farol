import { immutable } from "../../../../../src/ui/renderer/freeze";
import {
  RetiredReplyQuerySchema,
  RetiredReplyResponseSchema,
  type RetiredReplyData,
  type RetiredReplySend,
} from "../../../ipc/chat/replies";
import { ask } from "../../kit/ask";
import type { ReadSession } from "../../kit/session";
import { refusals } from "./refusals";

export type ArchivePage = Extract<RetiredReplyData, { kind: "archive-list" }>;

/** Asks for one page of the stored copies that follow `after`. */
export async function list(
  session: ReadSession,
  send: RetiredReplySend,
  after: string,
): Promise<ArchivePage> {
  const { result } = await ask(
    session,
    send,
    RetiredReplyQuerySchema.parse({ kind: "archive-list", after }),
    RetiredReplyResponseSchema,
    refusals,
  );
  // A failed status is no answer to the query either.
  const page = result.status === "ok" ? result.data : null;
  if (page?.kind !== "archive-list" || page.after !== after)
    throw new Error(refusals.crossed);
  return immutable(page);
}
