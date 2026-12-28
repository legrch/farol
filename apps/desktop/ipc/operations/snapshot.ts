import { z } from "zod";
import { OperationEntrySchema } from "./row.ts";

/** What the journal schema refused, as facts only: never values or paths. */
export const OperationRejectionSchema = z.strictObject({
  kind: z.string().max(80),
  issues: z
    .array(
      z.strictObject({
        path: z.string().max(120),
        code: z.string().max(40),
      }),
    )
    .max(4),
});
export type OperationRejection = z.infer<typeof OperationRejectionSchema>;
export const OperationsDiagnosticsSchema = z.strictObject({
  unmappedCodes: z.number().int().nonnegative().safe().default(0),
  writeFailures: z.number().int().nonnegative().safe(),
  droppedEntries: z.number().int().nonnegative().safe().default(0),
  unrecordedUncertainEntries: z.number().int().nonnegative().safe().default(0),
  // Entries the journal schema rejected; not a write failure.
  rejectedMetadata: z.number().int().nonnegative().safe().default(0),
  recentRejections: z.array(OperationRejectionSchema).max(5).default([]),
});
export const OperationsSnapshotSchema = z.strictObject({
  ...OperationsDiagnosticsSchema.shape,
  // Current writer memory only; never recovered from persisted entries.
  activeLifecycleIds: z.array(z.string().uuid()).max(20000).optional(),
  // Current host presentation only; never journal evidence or launch authority.
  connectionChecking: z.boolean().optional(),
  // A bounded read has not finished; cached rows may be stale.
  readPending: z.boolean().optional(),
  // A current segment could not be read completely; historical diagnostics
  // alone do not imply that the present snapshot is incomplete.
  readIncomplete: z.boolean().optional(),
  entries: z.array(OperationEntrySchema).max(20000),
  corruptLines: z.number().int().nonnegative().safe(),
});
export type OperationsSnapshot = z.infer<typeof OperationsSnapshotSchema>;

/** A stretch of the rows held that stands as it was: from where, and how many. */
type KeptRows = readonly [from: number, count: number];
/** The rows a delta of the log stands for: in the log's order, the stretches of
 * the rows held that stand and every other row itself. A row is never a list. */
export function rebuiltRows<T>(
  before: readonly T[],
  delta: readonly unknown[],
): T[] {
  return delta.flatMap((part) => {
    if (!Array.isArray(part)) return [part as T];
    const [from, count] = part as unknown as KeptRows;
    return before.slice(from, from + count);
  });
}
