import { z } from "zod";

const taskId = z.string().regex(/^t-[0-9a-f]{24}$/u);
const id = z.string().regex(/^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$/u);
const target = z.strictObject({
  taskId,
  operationId: id,
  binding: z.string().regex(/^[a-f0-9]{64}$/u),
  revision: z.string().regex(/^[1-9][0-9]{0,19}$/u),
});

export const AgentRequestSchema = z.discriminatedUnion("kind", [
  z.strictObject({ kind: z.literal("list") }),
  z.strictObject({ kind: z.literal("release"), target }),
  z.strictObject({ kind: z.literal("stop"), taskId, dispatchId: id }),
]);
export type AgentRequest = z.infer<typeof AgentRequestSchema>;
export type AskAgents = (request: AgentRequest) => Promise<unknown>;

const ended = z.enum(["completed", "failed", "interrupted", "needs_input"]);
const row = z
  .strictObject({
    taskId,
    folder: z.string().min(1).max(4096),
    dispatchId: id.optional(),
    lifecycle: z.enum([
      "outcome_unknown",
      "running",
      ...ended.options,
      "refused",
    ]),
    reportedLifecycle: ended.optional(),
    pending: z
      .enum(["create", "continue", "resume", "message", "cancel"])
      .optional(),
    canStop: z.boolean(),
    cancelRequested: z.boolean(),
    startedAt: z.iso.datetime().optional(),
    seenAt: z.iso.datetime().optional(),
    release: target.optional(),
    releasedAt: z.iso.datetime().optional(),
  })
  .refine((value) => {
    if (!value.release && !value.releasedAt) return true;
    return (
      !value.canStop &&
      !value.reportedLifecycle &&
      !(value.release && value.releasedAt) &&
      (!value.release || value.release.taskId === value.taskId) &&
      ((value.pending === "create" && value.lifecycle === "outcome_unknown") ||
        (value.pending === "continue" &&
          ended.safeParse(value.lifecycle).success))
    );
  });
export type AgentRow = z.infer<typeof row>;
export const AgentListSchema = z.strictObject({ rows: z.array(row).max(50) });
export const AgentReleasedSchema = z.strictObject({
  releasedAt: z.iso.datetime(),
});
export const AgentStoppedSchema = z.strictObject({
  requested: z.literal(true),
  ended: z.boolean(),
});
