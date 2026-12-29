import { z } from "zod";
import type { ProductTaskSchema } from "../ipc/task/task";

// The record shape `live-tasks.json` has on disk, as TypeScript reads it. The
// Go registry (`apps/engine/modules/task/infra/repos/registry`) parses and writes the
// file; the desktop takes only the address rule from here, and its tests check the
// file against the whole. The caller passes the task schema, the exported
// `ProductTaskSchema`.

export const LIVE_TASK_FILE_NAME = "live-tasks.json";
// The store refuses to decode a file larger than this before parsing it.
export const MAX_LIVE_TASK_BYTES = 128 * 1_024;
export const LIVE_TASK_CAPACITY = 5;
// The conversation address a live task may hold, by the browser's URL parser.
// Go's rule is looser, so whatever sends an address to it asks this first.
export const conversationAddressSchema = z.url().max(2_048);

const canonicalTimestampSchema = z.string().refine((value) => {
  const parsed = new Date(value);
  return !Number.isNaN(parsed.valueOf()) && parsed.toISOString() === value;
});

export function liveTaskRecordSchemas(taskSchema: typeof ProductTaskSchema) {
  // A stored task is a product task extended with the two fields the store
  // adds, and never an event-driven one: those are recreated at start, not
  // persisted.
  const storedTask = taskSchema
    .extend({
      provider: z.literal("chatgpt"),
      conversationUrl: conversationAddressSchema.nullable(),
    })
    .refine((task) => task.lifecycle !== "event_driven");
  const record = z.strictObject({
    schema: z.literal(1),
    revision: z.number().int().nonnegative(),
    tasks: z.array(storedTask).max(LIVE_TASK_CAPACITY),
    updatedAt: canonicalTimestampSchema,
  });
  return { storedTask, record };
}
