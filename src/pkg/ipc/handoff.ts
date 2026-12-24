import { z } from "zod";
import {
  CanonicalTimestampSchema,
  IdentifierSchema,
} from "../product-settings/scalar";

// The coding tasks ChatGPT starts, as the owner's window allows, reads and
// stops them. A task follows the engine's `task.handoff` row; what that wire
// does not carry is marked.

const taskId = z.string().regex(/^t-[0-9a-f]{24}$/u);
const dispatchId = z.string().min(1).max(128);

export const HandoffCommandSchema = z.discriminatedUnion("kind", [
  z.strictObject({ kind: z.literal("read") }),
  z.strictObject({ kind: z.literal("allow"), workspaceId: IdentifierSchema }),
  z.strictObject({ kind: z.literal("revoke") }),
  z.strictObject({ kind: z.literal("stop"), taskId, dispatchId }),
]);
export type HandoffCommand = z.infer<typeof HandoffCommandSchema>;

export const HandoffTaskSchema = z.strictObject({
  taskId,
  dispatchId: dispatchId.optional(),
  lifecycle: z.enum([
    "outcome_unknown",
    "running",
    "completed",
    "failed",
    "interrupted",
    "needs_input",
    "refused",
  ]),
  pending: z
    .enum(["create", "continue", "resume", "message", "cancel"])
    .optional(),
  cancelRequested: z.boolean(),
  /** `capabilities.cancel` of the task's status. */
  canStop: z.boolean(),
  /** Not on the wire. */
  folder: z.string().min(1).max(4096),
  /** Not on the wire. */
  startedAt: CanonicalTimestampSchema,
  /** When the engine last heard of the turn. Not on the wire. */
  seenAt: CanonicalTimestampSchema,
});
export type HandoffTask = z.infer<typeof HandoffTaskSchema>;

export const HandoffViewSchema = z.strictObject({
  /** The one folder ChatGPT may start tasks in, and until when. */
  allowed: z
    .strictObject({
      workspaceId: IdentifierSchema,
      until: CanonicalTimestampSchema,
    })
    .nullable(),
  /** Every task started this way, whatever is allowed now; newest first. */
  tasks: z.array(HandoffTaskSchema).max(50),
});
export type HandoffView = z.infer<typeof HandoffViewSchema>;

/** Why nothing was changed. */
export const HandoffRefusalSchema = z.enum([
  "HANDOFF_CODEX_UNAVAILABLE",
  "HANDOFF_FOLDER_REFUSED",
  "HANDOFF_REFUSED",
]);
export type HandoffRefusal = z.infer<typeof HandoffRefusalSchema>;

export const HandoffReplySchema = z.discriminatedUnion("ok", [
  z.strictObject({ ok: z.literal(true), view: HandoffViewSchema }),
  z.strictObject({
    ok: z.literal(false),
    code: z.enum([
      ...HandoffRefusalSchema.options,
      // Nothing serves coding tasks: the window shows none of it.
      "HANDOFF_UNAVAILABLE",
      "HANDOFF_UNREAD",
      "HANDOFF_OUTCOME_UNKNOWN",
    ]),
  }),
]);
export type HandoffReply = z.infer<typeof HandoffReplySchema>;
