import { z } from "zod";
import { ChatHistoryContextSchema } from "../../../../src/pkg/ipc/history";
import { RecoveryReadRequestSchema, RecoveryReadResultSchema } from "./archive";

// Reuse the stored-copy projection, with no folder or normal execution query.
export const RetiredReplyQuerySchema = RecoveryReadRequestSchema.refine(
  (value) => value.kind === "archive-list" || value.kind === "archive-read",
);
export const RetiredReplyRequestSchema = z.strictObject({
  context: ChatHistoryContextSchema,
  query: RetiredReplyQuerySchema,
});
export const RetiredReplyResponseSchema = z.strictObject({
  context: ChatHistoryContextSchema,
  result: RecoveryReadResultSchema.refine(
    (value) =>
      value.status !== "ok" ||
      value.data.kind === "archive-list" ||
      value.data.kind === "archive-read",
  ),
});
export type RetiredReplyRequest = z.infer<typeof RetiredReplyRequestSchema>;
export type RetiredReplyData = Extract<
  z.infer<typeof RetiredReplyResponseSchema>["result"],
  { status: "ok" }
>["data"];
/** The bridge call. Its answer is unparsed. */
export type RetiredReplySend = (
  request: RetiredReplyRequest,
) => Promise<unknown>;
