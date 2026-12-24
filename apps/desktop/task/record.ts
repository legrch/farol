import { z } from "zod";
import type { ProductTaskSchema } from "../../../src/modules/chat/contract/product-task";

// The record shape `live-tasks.json` has on disk, as TypeScript reads it. The
// Go registry (`apps/engine/modules/task/infra/repos/registry`) parses and writes the
// file; the promotion reader (`tooling/promotion-obligations.mjs`) validates
// it against this definition before deciding whether anything is still
// running. The two are held to one corpus
// (`tests/fixtures/live-task-registry-corpus.json`).
//
// Plain module by design: no class, no parameter properties, no enum, so
// Node's unflagged type stripping can load it from the `.mjs` CLI. It also
// carries no runtime import of `product-task.ts`: Node needs a full
// specifier for that (`../../modules/chat/contract/product-task.ts`) and
// `tsc` refuses `.ts` extensions under this project's options, so the task
// schema is a parameter instead. The caller passes the exported
// `ProductTaskSchema`; the type-only import above is erased by tsc and by
// Node's type stripping alike.

export const LIVE_TASK_FILE_NAME = "live-tasks.json";
// The store refuses to decode a file larger than this before parsing it;
// the promotion reader must refuse the same bytes, never read them as
// nothing running.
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
  // `turnInFlight` is runtime state of this run: it is never written, so a
  // record that carries it is refused rather than restored.
  const storedTask = taskSchema
    .omit({ turnInFlight: true })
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
