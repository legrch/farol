import { sameHistoryContext } from "../../../../../src/pkg/ipc/history";
import { immutable } from "../../../../../src/ui/renderer/freeze";
import {
  RetiredReplyQuerySchema,
  RetiredReplyResponseSchema,
  type RetiredReplyData,
  type RetiredReplySend,
} from "../../../ipc/chat/replies";
import type { ReadSession } from "../../kit/session";

export type ArchivePage = Extract<RetiredReplyData, { kind: "archive-list" }>;

/** Asks for one page of the stored copies that follow `after`. */
export async function list(
  session: ReadSession,
  send: RetiredReplySend,
  after: string,
): Promise<ArchivePage> {
  const query = RetiredReplyQuerySchema.parse({ kind: "archive-list", after });
  const asked = session.open();
  if (!asked) throw new Error("RETIRED_REPLY_UNAVAILABLE");
  const raw = await send({ context: asked.context, query });
  if (asked.superseded()) throw new Error("RETIRED_REPLY_STALE");
  const { context, result } = RetiredReplyResponseSchema.parse(raw);
  // A failed status is no answer to the query either.
  const page = result.status === "ok" ? result.data : null;
  if (
    !sameHistoryContext(context, asked.context) ||
    page?.kind !== "archive-list" ||
    page.after !== after
  )
    throw new Error("RETIRED_REPLY_CROSSED");
  return immutable(page);
}
