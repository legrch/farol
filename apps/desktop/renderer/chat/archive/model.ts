import type { RecoveryArchiveEntry } from "../../../ipc/chat/archive";
import type { ArchivePage } from "./list";
import type { ArchiveCopy } from "./read";

/** The rows shown so far with the page that was asked for after them. */
export function appendPage(
  rows: readonly RecoveryArchiveEntry[],
  page: ArchivePage,
): RecoveryArchiveEntry[] {
  let previous = page.after;
  for (const entry of page.entries) {
    if (entry.key <= previous || rows.some((row) => row.key === entry.key))
      throw Error("crossed_stored_page");
    previous = entry.key;
  }
  // Only a full page may name a successor, and it is the page's last key.
  if (
    page.next !== "" &&
    (page.entries.length !== 32 || page.next !== previous)
  )
    throw Error("crossed_stored_cursor");
  return [...rows, ...page.entries];
}

/** A copy must be the very row that was chosen, down to its length. */
export function checkCopy(
  chosen: RecoveryArchiveEntry,
  copy: ArchiveCopy,
): ArchiveCopy {
  const actual = copy.summary;
  if (
    (Object.keys(chosen) as (keyof RecoveryArchiveEntry)[]).some(
      (key) => chosen[key] !== actual[key],
    ) ||
    new TextEncoder().encode(copy.text).length !== actual.bytes
  )
    throw Error("crossed_stored_reply");
  return copy;
}
