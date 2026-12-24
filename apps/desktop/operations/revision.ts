import { randomUUID } from "node:crypto";

/**
 * Answers a window that names the revision it holds: while nothing changed,
 * nothing of the log crosses again. A revision belongs to this process and
 * moves whenever what would be told differs, a row by identity and the rest by
 * value, so rows must not be changed after they were told. Any other name,
 * whether none yet, one after a lost answer or one of an earlier run, is
 * answered in full, and a window that names none is told what it always was.
 */
export function revisions<T extends { entries: readonly unknown[] }>() {
  const run = randomUUID();
  let count = 0;
  let held: Readonly<{ rows: readonly unknown[]; rest: string }> | undefined;
  return (view: T, known?: unknown) => {
    if (typeof known !== "string") return view;
    const { entries, ...others } = view;
    const rest = JSON.stringify(others);
    if (
      !held ||
      held.rest !== rest ||
      held.rows.length !== entries.length ||
      entries.some((row, n) => row !== held!.rows[n])
    ) {
      held = { rows: [...entries], rest };
      count++;
    }
    const revision = `${run}:${count}`;
    return known === revision
      ? { unchanged: true as const, revision }
      : { ...view, revision };
  };
}
