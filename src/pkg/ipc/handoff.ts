import { z } from "zod";
import {
  CanonicalTimestampSchema,
  IdentifierSchema,
} from "../product-settings/scalar";

// The coding tasks ChatGPT starts, as the owner's window allows, reads and
// stops them. A task is a row of the engine's `task.owner.list`. No method of
// the engine saves or reads the permission of a folder yet.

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
  /** A stop would be asked of Codex now. */
  canStop: z.boolean(),
  /**
   * The end Codex reported of the current turn while nobody looked: the
   * lifecycle may still say running.
   */
  reportedLifecycle: z.enum(["completed", "failed", "interrupted"]).optional(),
  /** The path the task writes to. */
  folder: z.string().min(1).max(4096),
  /** The first and the last report of Codex that the journal retains. */
  startedAt: CanonicalTimestampSchema.optional(),
  seenAt: CanonicalTimestampSchema.optional(),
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
  /**
   * Every task started this way, whatever is allowed now: those that may be at
   * work first, then the last heard of.
   */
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
