import { OperationsSnapshotSchema } from "../../../apps/desktop/renderer/operations-contract";
import { operationsPatch, operationsReadFailure } from "./activity";
import type { ActivityEntry, WindowSnapshot } from "./contract";

const MOST_ENTRIES = 20000;

/** Whether two replies, or two parts of them, carry the same data. */
function same(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (!a || !b || typeof a !== "object" || typeof b !== "object") return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  const keys = Object.keys(a);
  return (
    keys.length === Object.keys(b).length &&
    keys.every(
      (key) =>
        Object.hasOwn(b, key) &&
        same(
          (a as Record<string, unknown>)[key],
          (b as Record<string, unknown>)[key],
        ),
    )
  );
}

const idOf = (entry: unknown): unknown =>
  entry && typeof entry === "object" ? (entry as { id?: unknown }).id : entry;

/** The rows a delta stands for: stretches of the rows held, as `[from, count]`,
 * and the rows that are new or changed, each in its place. */
const rebuilt = (before: readonly unknown[], delta: readonly unknown[]) =>
  delta.flatMap((part) =>
    Array.isArray(part)
      ? before.slice(part[0] as number, (part[0] + part[1]) as number)
      : [part],
  );

/** The row, marked as under way exactly when its writer says it is. */
function marked(
  row: ActivityEntry,
  running: ReadonlySet<string>,
): ActivityEntry {
  const inFlight =
    row.lifecycle?.phase === "started" && running.has(row.lifecycle.id);
  if (inFlight === (row.inFlight === true)) return row;
  if (inFlight) return { ...row, inFlight: true };
  const { inFlight: _, ...rest } = row;
  return rest;
}

type Named = Readonly<{
  revision?: unknown;
  unchanged?: unknown;
  since?: unknown;
  delta?: unknown;
}>;

/**
 * The window reads the operations log every 1.5 seconds. It names the revision
 * it holds: while that stands the reply carries no log, and after a change only
 * what the window lacks. A reply that repeats the last one publishes nothing,
 * and only the entries that changed are checked and projected: the others keep
 * the row they had.
 */
export function journalReader() {
  let published: unknown;
  let rows = new Map<unknown, Readonly<{ raw: unknown; row: ActivityEntry }>>();
  let listed: ActivityEntry[] = [];
  let unread = false;
  // The revision of what was last published, or none.
  let held = "";
  return {
    /** The revision to ask from. */
    known: (): string => held,
    /** What one reply changes; null when it says what the last one did. */
    read(answer: unknown): Partial<WindowSnapshot> | null {
      let reply = answer;
      let revision = "";
      if (answer && typeof answer === "object") {
        const {
          revision: name,
          unchanged,
          since,
          delta,
          ...log
        } = answer as Named;
        if (unchanged === true) {
          // Only what is held can be unchanged: else all of it is asked for.
          if (name !== held) held = "";
          return null;
        }
        if (typeof name === "string") [reply, revision] = [log, name];
        if (Array.isArray(delta)) {
          // And only what is held can be built upon.
          if (!held || since !== held) {
            held = "";
            return null;
          }
          const before = (published as { entries: unknown[] }).entries;
          reply = { ...log, entries: rebuilt(before, delta) };
        }
      }
      if (published !== undefined && same(published, reply)) {
        held = revision;
        return null;
      }
      const entries = (reply as { entries?: unknown } | null)?.entries;
      // Not a log the window can take: the schema throws and says why.
      if (!Array.isArray(entries) || entries.length > MOST_ENTRIES)
        return operationsPatch(OperationsSnapshotSchema.parse(reply));
      const kept = (entry: unknown) => {
        const known = rows.get(idOf(entry));
        return known && same(known.raw, entry) ? known.row : null;
      };
      const before = entries.map(kept);
      const result = OperationsSnapshotSchema.parse({
        ...(reply as object),
        entries: entries.filter((_, index) => !before[index]),
      });
      const patch = operationsPatch(result);
      const running = new Set(result.activeLifecycleIds);
      let fresh = 0;
      const activity = entries.map((_, index) => {
        const row = before[index];
        return row ? marked(row, running) : patch.activity![fresh++]!;
      });
      rows = new Map(
        entries.map((raw, index) => [
          idOf(raw),
          { raw, row: activity[index]! },
        ]),
      );
      if (
        activity.length !== listed.length ||
        activity.some((row, index) => row !== listed[index])
      )
        listed = activity;
      published = reply;
      held = revision;
      unread = false;
      return { ...patch, activity: listed };
    },
    /**
     * What a read that failed changes: it is said once, and null while reads go
     * on failing. The next reply is published whatever it says.
     */
    fail(): Partial<WindowSnapshot> | null {
      published = undefined;
      held = "";
      if (unread) return null;
      unread = true;
      return operationsReadFailure();
    },
  };
}
