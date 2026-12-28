import type { z } from "zod";
import type { OperationsSnapshotSchema } from "../../../ipc/operations/snapshot";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";

type Operations = z.infer<typeof OperationsSnapshotSchema>;

/** The activity list and diagnostics projected from one operations snapshot. */
export function operationsPatch(result: Operations): Partial<WindowSnapshot> {
  return {
    connectionChecking: result.connectionChecking === true,
    activity: result.entries.map((entry) => ({
      ...entry,
      ...(entry.lifecycle?.phase === "started" &&
      result.activeLifecycleIds?.includes(entry.lifecycle.id)
        ? { inFlight: true as const }
        : {}),
      taskId: "",
      turnId: "",
      generation: 0,
      label:
        entry.code === "FRESH_SESSION_INTERRUPTED_COMMAND_UNKNOWN"
          ? "Interrupted command: outcome unknown"
          : entry.kind.replaceAll("_", " ").replaceAll(".", " "),
      phase: entry.outcome === "unknown" ? "outcome_unknown" : entry.outcome,
      operation:
        [
          entry.target.workspace,
          entry.target.relativePath,
          entry.target.command,
          entry.target.handle
            ? `Handle ${entry.target.handle}${entry.target.start === "unknown" ? " (start unknown)" : ""}`
            : undefined,
        ]
          .filter(Boolean)
          .join(" · ") || null,
    })),
    activityDiagnostics: {
      readPending: result.readPending === true,
      readIncomplete: result.readIncomplete === true,
      corruptLines: result.corruptLines,
      writeFailures: result.writeFailures,
      droppedEntries: result.droppedEntries,
      unrecordedUncertainEntries: result.unrecordedUncertainEntries,
      unmappedCodes: result.unmappedCodes,
      rejectedMetadata: result.rejectedMetadata,
    },
  };
}

/** The diagnostic recorded when an operations read fails. */
export function operationsReadFailure(): Partial<WindowSnapshot> {
  return { activityDiagnostics: { corruptLines: 0, writeFailures: 1 } };
}
