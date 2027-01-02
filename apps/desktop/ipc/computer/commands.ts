import { z } from "zod";

const client = z.literal("claude-local").exactOptional();
const commandId = z.string().regex(/^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$/u);

export const CommandRequestSchema = z.discriminatedUnion("kind", [
  z.strictObject({ kind: z.literal("list") }),
  z.strictObject({ kind: z.literal("stop"), commandId, client }),
]);
export type AskCommands = (
  request: z.infer<typeof CommandRequestSchema>,
) => Promise<unknown>;

const row = z.strictObject({
  commandId,
  client,
  text: z.string().max(1600).optional(),
  folder: z.string().max(4096).optional(),
  startedAt: z
    .string()
    .regex(/^(0|[1-9][0-9]{0,15})$/u)
    .refine((value) => Number(value) <= 8640000000000000),
  state: z.enum(["running", "stopping", "requested", "exited", "unknown"]),
  canStop: z.boolean(),
});
export type CommandRow = z.infer<typeof row>;
export const CommandListSchema = z.strictObject({
  commands: z.array(row).max(50),
  more: z.boolean(),
});
export const CommandStoppedSchema = z.strictObject({
  ended: z.boolean(),
  client,
});
