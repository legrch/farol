import type { z } from "zod";
import type { ClientEventSchema } from "../../../../../src/modules/chat/contract/events";
import type { ActivityEntry } from "../../../../../src/ui/renderer/contract";
import { displayCode } from "../../../../../src/ui/renderer/outcome";

type ClientEvent = z.infer<typeof ClientEventSchema>;

/** One activity-history entry for a runtime event; `ordinal` makes it unique. */
export function eventEntry(
  event: ClientEvent,
  label: string | undefined,
  ordinal: number,
): ActivityEntry {
  return {
    id: `${event.taskId}:${event.turnId}:${event.generation}:${ordinal}`,
    taskId: event.taskId,
    turnId: event.turnId,
    generation: event.generation,
    label: label ?? "Task",
    kind: event.kind,
    at: event.at,
    phase: "phase" in event ? event.phase : null,
    operation: "operation" in event ? event.operation : null,
    code: "code" in event ? displayCode(event.code) : null,
  };
}

/** Live activity keeps only the newest 256 entries. */
export function appendActivity(
  activity: readonly ActivityEntry[],
  entry: ActivityEntry,
): ActivityEntry[] {
  return [...activity, entry].slice(-256);
}
