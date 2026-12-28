import {
  sameHistoryContext,
  type ChatHistoryContext,
} from "../../../../src/pkg/ipc/history";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";

/** Revisions captured before a read, compared again when its reply arrives. */
export type ReadRevisions = Readonly<{
  stale: number;
  history: number;
}>;

/** A read cannot start once the window is gone, stale or without context. */
export function readUnavailable(
  disposed: boolean,
  before: WindowSnapshot,
  hasTransport: boolean,
): boolean {
  return disposed || before.status !== "current" || !hasTransport;
}

/** A reply is stale when anything it was asked against has since moved. */
export function readSuperseded(input: {
  disposed: boolean;
  before: WindowSnapshot;
  now: WindowSnapshot;
  context: ChatHistoryContext;
  captured: ReadRevisions;
  current: ReadRevisions;
}): boolean {
  const { before, now, captured, current } = input;
  return (
    input.disposed ||
    now.status !== "current" ||
    captured.stale !== current.stale ||
    captured.history !== current.history ||
    before.buildId !== now.buildId ||
    !sameHistoryContext(input.context, now.chatHistoryContext)
  );
}

/** Same-context test that also treats two absent contexts as equal. */
export function sameOrBothAbsent(
  next: ChatHistoryContext | null,
  current: ChatHistoryContext | null,
): boolean {
  return (
    sameHistoryContext(next, current) || (next === null && current === null)
  );
}
