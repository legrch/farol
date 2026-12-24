import { randomUUID } from "node:crypto";

/** A stretch of the rows told before that stands as it was: from where, and how
 * many. */
export type KeptRows = readonly [from: number, count: number];

/** The rows as a window that holds `before` can rebuild them, or nothing when
 * that is no shorter than the rows themselves. A row is an object, so the two
 * kinds of part are told apart. */
function changes(
  before: readonly unknown[],
  rows: readonly unknown[],
): unknown[] | undefined {
  const places = new Map(before.map((row, place) => [row, place]));
  const parts: unknown[] = [];
  let run: [from: number, count: number] | undefined;
  for (const row of rows) {
    const place = places.get(row);
    if (place !== undefined && run && run[0] + run[1] === place) {
      run[1]++;
      continue;
    }
    run = place === undefined ? undefined : [place, 1];
    parts.push(run ?? row);
  }
  return parts.length < rows.length ? parts : undefined;
}

/**
 * Answers a window that names the revision it holds: while nothing changed,
 * nothing of the log crosses again, and after a change only what the window
 * lacks does, as `delta` in the order of the log. A revision belongs to this
 * process and moves whenever what would be told differs, a row by identity and
 * the rest by value, so rows must not be changed after they were told. Any other
 * name, whether none yet, one after a lost answer or one of an earlier run, is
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
    const before = held;
    // Only the rows of the revision told last are still at hand.
    const last = `${run}:${count}`;
    if (
      !before ||
      before.rest !== rest ||
      before.rows.length !== entries.length ||
      entries.some((row, n) => row !== before.rows[n])
    ) {
      held = { rows: [...entries], rest };
      count++;
    }
    const revision = `${run}:${count}`;
    if (known === revision) return { unchanged: true as const, revision };
    const delta =
      before && known === last ? changes(before.rows, entries) : undefined;
    return delta
      ? { ...others, revision, since: last, delta }
      : { ...view, revision };
  };
}
