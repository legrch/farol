import type { ChatHistorySend } from "../../../../../src/pkg/ipc/history";
import type { ReadSession } from "../../kit/session";
import { list, type HistoryPage } from "./list";
import { read, type HistoryAnswer, type HistoryKey } from "./read";

/** What the window can ask of the saved answers. */
export type HistoryReads = Readonly<{
  list(offset: number): Promise<HistoryPage>;
  read(offset: number, key: HistoryKey): Promise<HistoryAnswer>;
}>;

/** The operations, bound to the session that asks and to the bridge. */
export const reads = (
  session: ReadSession,
  send: ChatHistorySend,
): HistoryReads => ({
  list: (offset) => list(session, send, offset),
  read: (offset, key) => read(session, send, offset, key),
});
