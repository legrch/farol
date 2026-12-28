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

export type ArchiveCopy = Extract<RetiredReplyData, { kind: "archive-read" }>;

/** Asks for the text of one stored copy, named by its key and digest. */
export async function read(
  session: ReadSession,
  send: RetiredReplySend,
  key: string,
  digest: string,
): Promise<ArchiveCopy> {
  const { result } = await ask(
    session,
    send,
    RetiredReplyQuerySchema.parse({ kind: "archive-read", key, digest }),
    RetiredReplyResponseSchema,
    refusals,
  );
  // A failed status is no answer to the query either.
  const copy = result.status === "ok" ? result.data : null;
  if (
    copy?.kind !== "archive-read" ||
    copy.summary.key !== key ||
    copy.summary.digest !== digest
  )
    throw new Error(refusals.crossed);
  return immutable(copy);
}
