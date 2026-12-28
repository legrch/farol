import { sameHistoryContext } from "../../../../../src/pkg/ipc/history";
import { immutable } from "../../../../../src/ui/renderer/freeze";
import {
  RetiredReplyQuerySchema,
  RetiredReplyResponseSchema,
  type RetiredReplyData,
  type RetiredReplySend,
} from "../../../ipc/chat/replies";
import type { ReadSession } from "../../kit/session";

export type ArchiveCopy = Extract<RetiredReplyData, { kind: "archive-read" }>;

/** Asks for the text of one stored copy, named by its key and digest. */
export async function read(
  session: ReadSession,
  send: RetiredReplySend,
  key: string,
  digest: string,
): Promise<ArchiveCopy> {
  const query = RetiredReplyQuerySchema.parse({
    kind: "archive-read",
    key,
    digest,
  });
  const asked = session.open();
  if (!asked) throw new Error("RETIRED_REPLY_UNAVAILABLE");
  const raw = await send({ context: asked.context, query });
  if (asked.superseded()) throw new Error("RETIRED_REPLY_STALE");
  const { context, result } = RetiredReplyResponseSchema.parse(raw);
  // A failed status is no answer to the query either.
  const copy = result.status === "ok" ? result.data : null;
  if (
    !sameHistoryContext(context, asked.context) ||
    copy?.kind !== "archive-read" ||
    copy.summary.key !== key ||
    copy.summary.digest !== digest
  )
    throw new Error("RETIRED_REPLY_CROSSED");
  return immutable(copy);
}
