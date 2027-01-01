import { z } from "zod";
import { ProductTaskSchema } from "../../apps/desktop/ipc/task/task";
import { conversationAddressSchema } from "../../apps/desktop/chat/tabs/record";

// The record shape `live-tasks.json` has on disk, as TypeScript reads it. The
// Go registry (`apps/engine/modules/chat/infra/repos/registry`) parses and writes
// the file, and the tests check it against this shape.

export const LIVE_TASK_CAPACITY = 5;

const canonicalTimestampSchema = z.string().refine((value) => {
  const parsed = new Date(value);
  return !Number.isNaN(parsed.valueOf()) && parsed.toISOString() === value;
});

// A stored task is a product task extended with the two fields the store adds,
// and never an event-driven one: those are recreated at start, not persisted.
const storedTask = ProductTaskSchema.extend({
  provider: z.literal("chatgpt"),
  conversationUrl: conversationAddressSchema.nullable(),
}).refine((task) => task.lifecycle !== "event_driven");

export const liveTaskRecordSchema = z.strictObject({
  schema: z.literal(1),
  revision: z.number().int().nonnegative(),
  tasks: z.array(storedTask).max(LIVE_TASK_CAPACITY),
  updatedAt: canonicalTimestampSchema,
});
