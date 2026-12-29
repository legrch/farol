import { z } from "zod";
import type { ProductTaskSchema } from "../../apps/desktop/ipc/task/task";

// Compatibility fixture for earlier readers of live-tasks.json.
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
