import {
  sameHistoryContext,
  type ChatHistoryContext,
} from "../../../../../src/pkg/ipc/history";
import type { HistoryPage } from "./list";

const pageSize = 32;

/** An answer together with the history epoch it was asked in. */
export type Held<Answer> = Answer & Readonly<{ epoch: number }>;

/**
 * A held answer is shown only in the context and epoch it was asked in;
 * `context` is null where saved answers are unavailable.
 */
export function current<Value>(
  held: Held<{ context: ChatHistoryContext; value: Value }> | null,
  context: ChatHistoryContext | null,
  epoch: number,
): Value | null {
  return held &&
    held.epoch === epoch &&
    sameHistoryContext(held.context, context)
    ? held.value
    : null;
}

/** Where the page before this one starts; null on the first page. */
export function previousOffset(page: HistoryPage["value"]): number | null {
  return page.offset === 0 ? null : Math.max(0, page.offset - pageSize);
}

/** Where the page after this one starts; null on the last page. */
export function nextOffset(page: HistoryPage["value"]): number | null {
  return page.offset + page.entries.length >= page.total
    ? null
    : page.offset + pageSize;
}
