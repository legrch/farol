import type { RetiredReplySend } from "../../../ipc/chat/replies";
import type { ReadSession } from "../../kit/session";
import { list, type ArchivePage } from "./list";
import { read, type ArchiveCopy } from "./read";

/** What the window can ask of the archive. */
export type ArchiveReads = Readonly<{
  list(after: string): Promise<ArchivePage>;
  read(key: string, digest: string): Promise<ArchiveCopy>;
}>;

/** The operations, bound to the session that asks and to the bridge. */
export const reads = (
  session: ReadSession,
  send: RetiredReplySend,
): ArchiveReads => ({
  list: (after) => list(session, send, after),
  read: (key, digest) => read(session, send, key, digest),
});
