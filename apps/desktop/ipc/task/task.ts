import { z } from "zod";
import type { CommandEffect } from "../operations/effect";

const ProductTaskIdentifierSchema = z.string().min(1).max(120);
const ProductTaskCapabilityLabelSchema = z.string().trim().min(1).max(120);
export const ProductTaskLifecycleSchema = z.enum([
  "event_driven",
  "idle",
  "running",
  "cancelled",
  "completed",
  "failed",
  "outcome_unknown",
]);

export const ProductTaskAgentSchema = z.strictObject({
  assignmentBindingSha256: z
    .string()
    .regex(/^[a-f0-9]{64}$/u)
    .optional(),
  phase: z.enum([
    "running",
    "completed",
    "cancelled",
    "failed",
    "outcome_unknown",
  ]),
  workspaceId: ProductTaskIdentifierSchema,
  parentDelivery: z.enum(["not_applicable", "pending", "acknowledged"]),
  workspaceEnforcement: z.enum(["not_applicable", "verified"]),
  resultAvailable: z.boolean(),
  // A running child whose host could not be read, as an earlier version
  // recorded it.
  observation: z.enum(["current", "unavailable"]).optional(),
});

export const ProductTaskContextSchema = z.strictObject({
  epoch: z.number().int().positive(),
  phase: z.enum([
    "active",
    "quiescing",
    "checkpoint_requested",
    "validated",
    "durably_stored",
    "handoff_offered",
    "host_context_confirmed",
    "old_epoch_retired",
    "blocked",
    "outcome_unknown",
  ]),
  source: z.enum(["retained_agent", "canonical_history"]).nullable(),
  code: z.string().min(1).max(160).nullable(),
});

export const ProductTaskSchema = z.strictObject({
  taskId: ProductTaskIdentifierSchema,
  sessionId: ProductTaskIdentifierSchema,
  turnId: ProductTaskIdentifierSchema,
  label: z.string().trim().min(1).max(80),
  provider: z.enum(["fixture", "chatgpt"]),
  requestedModel: ProductTaskCapabilityLabelSchema.nullable(),
  observedModel: ProductTaskCapabilityLabelSchema.nullable(),
  requestedMode: ProductTaskCapabilityLabelSchema.nullable(),
  observedMode: ProductTaskCapabilityLabelSchema.nullable(),
  hasComputer: z.boolean(),
  pinned: z.boolean(),
  lifecycle: ProductTaskLifecycleSchema,
  agent: ProductTaskAgentSchema.nullable().optional(),
  context: ProductTaskContextSchema.nullable().optional(),
});

export const ProductTasksStateSchema = z.strictObject({
  revision: z.number().int().nonnegative(),
  tasks: z.array(ProductTaskSchema).max(5),
});

export const ProductTaskCommandSchema = z.discriminatedUnion("kind", [
  z.strictObject({ kind: z.literal("task.create-chatgpt") }),
  z.strictObject({
    kind: z.literal("task.activate"),
    taskId: ProductTaskIdentifierSchema,
  }),
  z.strictObject({
    kind: z.literal("task.rename"),
    taskId: ProductTaskIdentifierSchema,
    label: z.string().trim().min(1).max(80),
  }),
  z.strictObject({
    kind: z.literal("task.pin"),
    taskId: ProductTaskIdentifierSchema,
    pinned: z.boolean(),
  }),
  z.strictObject({
    kind: z.literal("task.close"),
    taskId: ProductTaskIdentifierSchema,
  }),
  z.strictObject({
    kind: z.literal("task.cancel"),
    taskId: ProductTaskIdentifierSchema,
  }),
]);

export const ProductTaskCommandResultSchema = z.discriminatedUnion("ok", [
  z.strictObject({
    ok: z.literal(true),
    state: ProductTasksStateSchema,
    selectedTaskId: ProductTaskIdentifierSchema.nullable(),
  }),
  z
    .strictObject({
      ok: z.literal(false),
      error: z.enum([
        "TASK_COMMAND_INVALID",
        "TASKS_UNAVAILABLE",
        "CHATGPT_CONNECTION_NOT_VERIFIED",
        "TASK_CAPACITY_REACHED",
        "TASK_ROUTE_UNAVAILABLE",
        "TASK_NOT_FOUND",
        "TASK_SURFACE_UNREACHABLE",
        "TASK_OPERATION_IN_PROGRESS",
        "TASK_STATE_UNAVAILABLE",
        "TASK_OUTCOME_UNKNOWN",
        "TASK_NOT_RUNNING",
        "TASK_CANCEL_FAILED",
        "TASK_CANCEL_PAGE_CHANGED",
      ]),
      // Only a Cancel refused before the click needs to disambiguate its code.
      effect: z.literal("refused").optional(),
      state: ProductTasksStateSchema,
    })
    .refine(
      (answer) =>
        answer.effect === undefined || answer.error === "TASK_CANCEL_FAILED",
    ),
]);

type TaskError = Extract<ProductTaskCommandResult, { ok: false }>["error"];

// An older Cancel failure can also mean the click ran. Only the owner of the
// ticket can prove otherwise. Every new diagnostic needs an explicit decision.
const failureEffects = {
  TASK_COMMAND_INVALID: "refused",
  TASKS_UNAVAILABLE: "refused",
  CHATGPT_CONNECTION_NOT_VERIFIED: "refused",
  TASK_CAPACITY_REACHED: "refused",
  TASK_ROUTE_UNAVAILABLE: "refused",
  TASK_NOT_FOUND: "refused",
  TASK_SURFACE_UNREACHABLE: "refused",
  TASK_OPERATION_IN_PROGRESS: "refused",
  TASK_STATE_UNAVAILABLE: "refused",
  TASK_OUTCOME_UNKNOWN: "unknown",
  TASK_NOT_RUNNING: "refused",
  TASK_CANCEL_FAILED: "unknown",
  TASK_CANCEL_PAGE_CHANGED: "refused",
} as const satisfies Record<
  TaskError,
  Extract<CommandEffect, "refused" | "unknown">
>;

export const ProductTaskReceiptSchema =
  ProductTaskCommandResultSchema.transform((answer) =>
    answer.ok
      ? { ...answer, effect: "applied" as const }
      : { ...answer, effect: answer.effect ?? failureEffects[answer.error] },
  );
export type ProductTaskReceipt = z.infer<typeof ProductTaskReceiptSchema>;

export type ProductTask = z.infer<typeof ProductTaskSchema>;
export type ProductTaskLifecycle = z.infer<typeof ProductTaskLifecycleSchema>;
export type ProductTaskContext = z.infer<typeof ProductTaskContextSchema>;
export type ProductTasksState = z.infer<typeof ProductTasksStateSchema>;
export type ProductTaskCommand = z.infer<typeof ProductTaskCommandSchema>;
export type ProductTaskCommandResult = z.infer<
  typeof ProductTaskCommandResultSchema
>;
