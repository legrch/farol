import type { ChatHistoryContext } from "../../../../src/pkg/ipc/history";

/** One read asked of the current app session. */
export type Read = Readonly<{
  context: ChatHistoryContext;
  /** Anything the read was asked against has since moved. */
  superseded(): boolean;
}>;

/** What an operation knows of the window that reads through it. */
export type ReadSession = Readonly<{
  /** null where a read is not available now. */
  open(): Read | null;
}>;
