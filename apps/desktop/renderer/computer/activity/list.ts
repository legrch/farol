import {
  OperationsSnapshotSchema,
  rebuiltRows,
} from "../../../ipc/operations/snapshot";
import type { ActivityEntry } from "./entry";
import type { WindowSnapshot } from "../../contract/snapshot";
import { operationsPatch, operationsReadFailure } from "./rows";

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

/** What names the rows of a reply, and the rows themselves where it has any. */
type Named = Readonly<{
  revision?: unknown;
  since?: unknown;
  delta?: unknown;
  entries?: unknown;
}>;

/**
 * The window reads the operations log every 1.5 seconds. It names the revision
 * it holds: while that stands the reply carries no rows, and after a change
 * only what the window lacks. A reply that repeats the last one publishes
 * nothing, and only the entries that changed are checked and projected: the
 * others keep the row they had.
 */
export function journalReader() {
  let published: unknown;
  let rows = new Map<unknown, Readonly<{ raw: unknown; row: ActivityEntry }>>();
  let listed: ActivityEntry[] = [];
  let unread = false;
  // The revision of what was last published, or none, and its rows in the
  // places a delta names them by, one that cannot be read left empty.
  let held = "";
  let base: readonly unknown[] = [];
  return {
    /** The revision to ask from. */
    known: (): string => held,
    /** What one reply changes; null when it says what the last one did. */
    read(answer: unknown): Partial<WindowSnapshot> | null {
      let reply = answer;
      let revision = "";
      let places = base;
      if (answer && typeof answer === "object") {
        const { revision: name, since, delta, ...log } = answer as Named;
        if (typeof name === "string") {
          // A reply without its rows, or with a delta of them, stands only on
          // the rows held: else all of them are asked for.
          const stands = Array.isArray(delta)
            ? since === held
            : Boolean(log.entries) || name === held;
          if (!stands) {
            held = "";
            return null;
          }
          if (Array.isArray(delta)) places = rebuiltRows(base, delta);
          else if (Array.isArray(log.entries)) places = log.entries;
          revision = name;
          reply = {
            ...log,
            entries:
              places === base
                ? (published as { entries: unknown }).entries
                : places.filter((row) => row !== null),
          };
        }
      }
      if (published !== undefined && same(published, reply)) {
        [held, base] = [revision, places];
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
      [held, base] = [revision, places];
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

/** The part of the bridge that reads the log; a host may have none. */
export type Log = Readonly<{
  operations?(known?: string): Promise<unknown>;
}>;

/**
 * The read the window repeats. One is under way at a time, none starts once the
 * window is closed, and an answer that arrives after that changes nothing.
 */
export function list(
  log: Log,
  closed: () => boolean,
  publish: (changed: Partial<WindowSnapshot>) => void,
): () => Promise<void> {
  const journal = journalReader();
  let reading = false;
  return async () => {
    if (!log.operations || reading || closed()) return;
    reading = true;
    try {
      const reply = await log.operations(journal.known());
      if (closed()) return;
      const changed = journal.read(reply);
      if (changed) publish(changed);
    } catch {
      if (closed()) return;
      const failed = journal.fail();
      if (failed) publish(failed);
    } finally {
      reading = false;
    }
  };
}
