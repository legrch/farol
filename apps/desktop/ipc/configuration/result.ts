import { z } from "zod";
import { IdentifierSchema } from "./scalar.ts";
import { ProductConfigurationSnapshotSchema } from "./settings.ts";
import { ProductConfigurationEvidenceSchema } from "./evidence.ts";
import {
  ConnectorAttemptSchema,
  ConnectorSetupReceiptSchema,
} from "./connector.ts";
import type { CommandEffect } from "../operations/effect.ts";

// The diagnostic and its effect are one declaration. Keep the wire enum in order.
const failures = [
  ["SETTINGS_UNAVAILABLE", "refused"],
  ["ONBOARDING_HELP_OPEN_FAILED", "refused"],
  ["SETTINGS_INPUT_INVALID", "refused"],
  ["SETUP_INCOMPLETE", "refused"],
  ["SETTINGS_WRITE_FAILED", "unknown"],
  ["SETTINGS_READ_FAILED", "refused"],
  ["SETTINGS_CHANGE_NOT_SAVED", "refused"],
  ["SETTINGS_SAVED_ACCESS_UNPROVEN", "unknown"],
  ["SETTINGS_NOT_SAVED", "refused"],
  ["SETTINGS_NOT_SAVED_CONNECTION_STOPPED", "refused"],
  ["SETTINGS_NOT_SAVED_KEY_SAVED", "refused"],
  ["SETTINGS_NOT_SAVED_FOLDER_SAVED", "refused"],
  ["SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART", "refused"],
  ["SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART", "unknown"],
  // Full access is saved; something its write withdrew is not restored.
  ["SETTINGS_SAVED_NOT_RESTORED", "refused"],
  ["CHATGPT_ROUTE_UNAVAILABLE", "refused"],
  ["CHATGPT_CONVERSATION_UNCONFIRMED", "unknown"],
  ["CHATGPT_CONVERSATION_REFUSED", "refused"],
  ["CHATGPT_CONVERSATION_BUSY", "refused"],
  ["CHATGPT_PROMPT_TOO_LARGE", "refused"],
  ["CHATGPT_ACCOUNT_UNAVAILABLE", "refused"],
  ["CHATGPT_ACCOUNT_CHANGED", "refused"],
  ["CHATGPT_ACCOUNT_CONFIRMATION_INVALID", "refused"],
  ["CHATGPT_ACCOUNT_APPROVAL_UNCONFIRMED", "unknown"],
  ["CHATGPT_SIGN_IN_IN_PROGRESS", "refused"],
  ["CHATGPT_PAGE_UNREACHABLE", "refused"],
  ["CHATGPT_SIGN_IN_REQUIRED", "refused"],
  ["CHATGPT_CONNECTION_NOT_VERIFIED", "refused"],
  ["CHATGPT_TASK_IN_PROGRESS", "refused"],
  ["CHATGPT_TASK_PREVIEW_PENDING", "refused"],
  ["CHATGPT_TASK_PREVIEW_NOT_FOUND", "refused"],
  ["CHATGPT_TASK_PREVIEW_EXPIRED", "refused"],
  ["CHATGPT_TASK_REQUIRES_REVIEW", "refused"],
  ["CHATGPT_TASK_JOURNAL_FAILED", "refused"],
  ["CHATGPT_TASK_PROMOTION_PENDING", "refused"],
  ["CHATGPT_TASK_RESULT_NOT_FOUND", "refused"],
  ["CHATGPT_CONVERSATION_STATE_FAILED", "refused"],
  ["CHATGPT_CONVERSATION_REVIEW_REQUIRED", "refused"],
  ["CHATGPT_ATTACHMENT_PICKER_CANCELLED", "skipped"],
  ["CHATGPT_ATTACHMENT_SELECTION_INVALID", "refused"],
  ["CHATGPT_ATTACHMENT_TYPE_UNSUPPORTED", "refused"],
  ["CHATGPT_ATTACHMENT_TOO_LARGE", "refused"],
  ["CHATGPT_ATTACHMENT_STAGING_FAILED", "refused"],
  ["CHATGPT_ATTACHMENT_REFERENCE_MISSING", "refused"],
  ["CHATGPT_ATTACHMENT_PREVIEW_PENDING", "refused"],
  ["CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND", "refused"],
  ["CHATGPT_ATTACHMENT_PREVIEW_EXPIRED", "refused"],
  ["CLAUDE_FOLDER_NOT_APPROVED", "refused"],
  ["CLAUDE_FOLDER_REQUIRED", "refused"],
  ["WORKSPACE_NOT_FOUND", "refused"],
  ["WORKSPACE_PICKER_CANCELLED", "skipped"],
  ["WORKSPACE_SELECTION_INVALID", "refused"],
  ["WORKSPACE_SELECTION_PROTECTED", "refused"],
  ["WORKSPACE_LIMIT_REACHED", "refused"],
  ["WORKSPACE_VERIFICATION_FAILED", "refused"],
  ["WORKSPACE_FILE_PICKER_CANCELLED", "skipped"],
  ["WORKSPACE_FILE_SELECTION_INVALID", "refused"],
  ["WORKSPACE_PATH_REFUSED", "refused"],
  ["WORKSPACE_PATH_EXCLUDED", "refused"],
  ["WORKSPACE_ROOT_CHANGED", "refused"],
  ["WORKSPACE_NOT_A_FILE", "refused"],
  ["WORKSPACE_FILE_TOO_LARGE", "refused"],
  ["WORKSPACE_NOT_TEXT", "refused"],
  ["WORKSPACE_SEARCH_TIMEOUT", "refused"],
  ["WORKSPACE_VERIFICATION_REQUIRED", "refused"],
  ["WORKSPACE_READ_FAILED", "refused"],
  ["WORKSPACE_COMMAND_APPROVAL_REQUIRED", "refused"],
  ["WORKSPACE_COMMAND_UNAVAILABLE", "refused"],
  ["WORKSPACE_COMMAND_CANCELLED", "refused"],
  ["WORKSPACE_COMMAND_TIMEOUT", "refused"],
  ["WORKSPACE_COMMAND_OUTPUT_TOO_LARGE", "refused"],
  ["WORKSPACE_NOT_GIT_REPOSITORY", "refused"],
  ["WORKSPACE_GIT_HEAD_UNBORN", "refused"],
  ["WORKSPACE_GIT_METADATA_NOT_APPROVED", "refused"],
  ["WORKSPACE_GIT_ALTERNATES_UNSUPPORTED", "refused"],
  ["WORKSPACE_INDEX_CHANGED_DURING_SNAPSHOT", "refused"],
  ["WORKSPACE_CHANGED_DURING_SNAPSHOT", "refused"],
  ["WORKSPACE_TRACKED_LIST_TOO_LARGE", "refused"],
  ["WORKSPACE_TRACKED_PATH_UNSUPPORTED", "refused"],
  ["WORKSPACE_SNAPSHOT_TOO_LARGE", "refused"],
  ["WORKSPACE_SNAPSHOT_CROSS_VOLUME", "refused"],
  ["WORKSPACE_SNAPSHOT_CLONE_UNSUPPORTED", "refused"],
  ["WORKSPACE_COMMAND_FAILED", "refused"],
  ["WORKSPACE_WRITE_APPROVAL_REQUIRED", "refused"],
  ["WORKSPACE_MUTATION_IN_PROGRESS", "refused"],
  ["WORKSPACE_MUTATION_PREVIEW_NOT_FOUND", "refused"],
  ["WORKSPACE_MUTATION_PREVIEW_EXPIRED", "refused"],
  ["WORKSPACE_MUTATION_CONFLICT", "refused"],
  ["WORKSPACE_EDIT_NO_MATCH", "refused"],
  ["WORKSPACE_EDIT_NOT_UNIQUE", "refused"],
  ["WORKSPACE_METADATA_NOT_KEPT", "refused"],
  ["WORKSPACE_MUTATION_OUTCOME_UNKNOWN", "unknown"],
  ["WORKSPACE_MUTATION_FAILED", "refused"],
  ["WORKSPACE_MUTATION_NOT_PENDING", "refused"],
  ["WORKSPACE_MUTATION_NOT_ADMITTED", "refused"],
  ["WORKSPACE_MUTATION_RESULT_PENDING", "refused"],
  ["SUPPORT_EXPORT_CANCELLED", "skipped"],
  ["SUPPORT_EXPORT_FAILED", "refused"],
  ["SUPPORT_EXPORT_OUTCOME_UNKNOWN", "unknown"],
  ["CODEX_HOST_PICKER_CANCELLED", "skipped"],
  ["CODEX_HOST_NOT_CONFIGURED", "refused"],
  ["CODEX_TASK_ROUTE_REFUSED", "refused"],
  ["CODEX_TASK_OBSERVATION_REFUSED", "refused"],
  ["CODEX_TASK_ROUTE_UNAVAILABLE", "refused"],
  ["CODEX_SHARED_SOCKET_NOT_FOUND", "refused"],
  ["CODEX_SHARED_SOCKET_ACCESS_DENIED", "refused"],
  ["CODEX_SHARED_SOCKET_ALIAS_UNSUPPORTED", "refused"],
  ["CODEX_SHARED_SOCKET_INVALID_TARGET", "refused"],
  ["CODEX_SHARED_SOCKET_CHECK_FAILED", "refused"],
  ["CODEX_SHARED_PROXY_LAUNCH_FAILED", "refused"],
  ["CODEX_SHARED_PROXY_PIPE_FAILED", "refused"],
  ["CODEX_SHARED_PROXY_EXITED", "refused"],
  ["CODEX_SHARED_PROXY_TIMEOUT", "refused"],
  ["CODEX_SHARED_PROXY_INVALID_IDENTITY", "refused"],
  ["CODEX_SHARED_PROXY_PROTOCOL_ERROR", "refused"],
  ["CODEX_SHARED_PROXY_RPC_ERROR", "refused"],
  ["CODEX_HOST_SELECTION_INVALID", "refused"],
  ["CODEX_HOST_EXECUTABLE_UNSAFE", "refused"],
  ["CODEX_HOST_INCOMPATIBLE", "refused"],
  ["CODEX_HOST_PROBE_FAILED", "refused"],
  ["CODEX_HOST_RECHECK_REQUIRED", "refused"],
  ["AUTHORITY_CHANGE_IN_PROGRESS", "refused"],
  ["AUTHORITY_STOP_UNFINISHED", "refused"],
  ["CODEX_HOST_DISCOVERY_FAILED", "refused"],
  ["CODEX_HOST_DISCOVERY_CANDIDATE_STALE", "refused"],
  ["SUPPORT_EXPORT_TOO_LARGE", "refused"],
  ["TUNNEL_CLIENT_PICKER_CANCELLED", "skipped"],
  ["TUNNEL_CLIENT_SELECTION_INVALID", "refused"],
  ["TUNNEL_CLIENT_EXECUTABLE_UNSAFE", "refused"],
  ["TUNNEL_CLIENT_INCOMPATIBLE", "refused"],
  ["TUNNEL_CLIENT_PROBE_FAILED", "refused"],
  ["TUNNEL_CLIENT_DISCOVERY_FAILED", "refused"],
  ["TUNNEL_CLIENT_DISCOVERY_CANDIDATE_STALE", "refused"],
  ["CONNECTOR_CREDENTIAL_REQUIRED", "refused"],
  ["CONNECTOR_CREDENTIAL_STORE_FAILED", "refused"],
  ["CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN", "unknown"],
  ["CONNECTOR_WORKSPACE_REQUIRED", "refused"],
  ["CONNECTOR_WORKSPACE_LIMIT", "refused"],
  ["CONNECTOR_CONFIGURE_FAILED", "refused"],
  ["CONNECTOR_DOCTOR_FAILED", "refused"],
  ["CONNECTOR_TUNNEL_EXITED", "refused"],
  ["CONNECTOR_START_FAILED", "refused"],
  ["CONNECTOR_START_LIMIT", "refused"],
  ["CONNECTOR_STOPPED_BY_OWNER", "refused"],
  // The engine asks before each effect whether its image is still the one it
  // started from, and refuses the start.
  ["CONNECTOR_EXECUTION_RESOURCES_UNCONFIRMED", "refused"],
  ["CONNECTOR_RUNTIME_UNREACHABLE", "refused"],
  ["CONNECTOR_RUNTIME_OUTCOME_UNKNOWN", "unknown"],
  ["CONNECTOR_RECOVERY_PENDING_OPERATION", "refused"],
  ["CONNECTOR_RECOVERY_AUTHORITY_UNAVAILABLE", "refused"],
  ["CONNECTOR_RECOVERY_UNAVAILABLE", "refused"],
  ["CONNECTOR_ALREADY_RUNNING", "refused"],
  ["COMPUTER_FENCE_UNHELD", "refused"],
  ["CONNECTOR_STOP_REQUIRED", "refused"],
  ["CONNECTOR_STOP_UNCONFIRMED", "unknown"],
  ["CONNECTOR_EARLIER_CLIENT_ENDING", "unknown"],
  ["CONNECTOR_SETUP_BINDING_CHANGED", "refused"],
  ["CONNECTOR_RECOVERY_STALE", "refused"],
  ["CONNECTOR_SETUP_STEP_UNCONFIRMED", "unknown"],
  ["CONNECTOR_APP_TARGET_REQUIRED", "refused"],
  ["CONNECTOR_APP_VERIFICATION_NOT_READY", "refused"],
  ["CONNECTION_CHECK_OUTCOME_UNKNOWN", "unknown"],
  // The saved settings keep the pending verification and hold what depends on it.
  ["CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN", "refused"],
  ["CONNECTOR_APP_VERIFICATION_STATE_CHANGED", "refused"],
  ["CONNECTOR_POLLING_EXPIRED", "refused"],
  ["CHATGPT_APP_SELECTION_MISSING", "refused"],
  ["CHATGPT_APP_SELECTION_AMBIGUOUS", "refused"],
  ["CHATGPT_APP_SELECTION_CONFLICT", "refused"],
  ["CHATGPT_APP_SELECTION_LOST", "refused"],
  ["CHATGPT_COMPOSER_DRAFT_PRESENT", "refused"],
  ["CHATGPT_COMPOSER_UNAVAILABLE", "refused"],
  ["CHATGPT_UI_UNRECOGNIZED", "refused"],
  ["CHATGPT_SUBMIT_UNAVAILABLE", "refused"],
  ["CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT", "refused"],
  ["CHATGPT_TEMPORARY_CHAT_REQUIRED", "refused"],
  ["CHATGPT_INSTANT_MODEL_REQUIRED", "refused"],
  ["MODEL_CONFIG_ROLLBACK_FAILED", "refused"],
  ["MODEL_CONFIG_ROLLBACK_UNKNOWN", "unknown"],
  ["MODEL_CONFIG_SYMLINK", "refused"],
  ["MODEL_CONFIG_MALFORMED", "refused"],
] as const satisfies readonly (readonly [
  string,
  Exclude<CommandEffect, "applied">,
])[];

const effects = new Map(failures);
export const dismissedDialogs: ReadonlySet<string> = new Set(
  failures.filter(([, effect]) => effect === "skipped").map(([code]) => code),
);

const FolderGuideResultSchema = z.strictObject({
  operationId: IdentifierSchema,
  state: z.enum(["done", "busy", "changed", "unknown", "failed", "refused"]),
  step: z
    .enum([
      "stop",
      "access",
      "commands",
      "policy",
      "git",
      "verify",
      "check",
      "start",
    ])
    .optional(),
  code: z.string().min(1).max(256).optional(),
  workspaceId: IdentifierSchema.optional(),
  reconnected: z.boolean(),
  leftStopped: z.boolean(),
});
export type FolderGuideResult = z.infer<typeof FolderGuideResultSchema>;

// Only a settled preview decision belongs to this operation.
const ReadPreviewSchema = z.strictObject({
  attemptId: IdentifierSchema,
  operationId: IdentifierSchema,
  next: z.enum(["busy", "send", "preserved", "dropped", "review", "given"]),
});
export type ReadPreviewDecision = z.infer<typeof ReadPreviewSchema>;

const DiscardSchema = z.strictObject({
  operationId: IdentifierSchema,
  next: z.enum(["again", "blocked"]),
});
export type DiscardDecision = z.infer<typeof DiscardSchema>;

export const ProductConfigurationResultSchema = z
  .discriminatedUnion("ok", [
    z.strictObject({
      ok: z.literal(true),
      snapshot: ProductConfigurationSnapshotSchema,
      offered: IdentifierSchema.optional(),
      guide: FolderGuideResultSchema.optional(),
      evidence: ProductConfigurationEvidenceSchema.optional(),
      connectorSetup: ConnectorSetupReceiptSchema.optional(),
      // Saved, with something after it that was not confirmed or recorded.
      caveat: z
        .enum(["CONNECTOR_STOP_UNCONFIRMED", "SETTINGS_SAVED_ACCESS_HELD"])
        .optional(),
      // The read-only preview this answer gave up.
      discarded: IdentifierSchema.optional(),
    }),
    z.strictObject({
      ok: z.literal(false),
      error: z.enum(failures.map(([code]) => code)),
      readPreview: ReadPreviewSchema.optional(),
      discard: DiscardSchema.optional(),
      snapshot: ProductConfigurationSnapshotSchema,
      offered: IdentifierSchema.optional(),
      guide: FolderGuideResultSchema.optional(),
      connectorAttempt: ConnectorAttemptSchema.optional(),
      connectorSetup: ConnectorSetupReceiptSchema.optional(),
      // When a start refused for the number made lately is admitted again.
      retryAtMillis: z
        .string()
        .regex(/^[0-9]{1,15}$/u)
        .optional(),
    }),
  ])
  .superRefine((result, context) => {
    if (
      result.ok &&
      result.discarded &&
      (result.evidence || result.guide || result.connectorSetup)
    )
      context.addIssue({
        code: "custom",
        path: ["discarded"],
        message: "A discarded preview has no other evidence.",
      });
    if (
      !result.ok &&
      result.discard &&
      (effects.get(result.error) !== "refused" ||
        result.readPreview ||
        result.guide ||
        result.connectorAttempt ||
        result.connectorSetup ||
        result.retryAtMillis !== undefined ||
        (result.discard.next === "blocked"
          ? result.error !== "CHATGPT_CONVERSATION_REFUSED" &&
            result.error !== "CHATGPT_TASK_PREVIEW_NOT_FOUND"
          : result.error !== "CHATGPT_TASK_IN_PROGRESS" &&
            result.error !== "CHATGPT_TASK_REQUIRES_REVIEW" &&
            result.error !== "AUTHORITY_CHANGE_IN_PROGRESS" &&
            result.error !== "SETTINGS_UNAVAILABLE"))
    )
      context.addIssue({
        code: "custom",
        path: ["discard"],
        message: "Discard decision is inconsistent.",
      });
    if (!result.ok && result.readPreview) {
      const { next } = result.readPreview;
      if (
        (next !== "given" && effects.get(result.error) !== "refused") ||
        (next === "given" &&
          result.error !== "CHATGPT_CONVERSATION_UNCONFIRMED") ||
        (next === "busy") !== (result.error === "CHATGPT_CONVERSATION_BUSY") ||
        (next === "send" && result.error !== "CHATGPT_CONVERSATION_REFUSED") ||
        (next === "review" &&
          result.error !== "CHATGPT_TASK_REQUIRES_REVIEW") ||
        result.guide ||
        result.connectorAttempt ||
        result.connectorSetup ||
        result.retryAtMillis !== undefined
      )
        context.addIssue({
          code: "custom",
          path: ["readPreview"],
          message: "Preview decision is inconsistent.",
        });
    }
    const guide = result.guide;
    if (
      guide &&
      (result.ok !== (guide.state === "done") ||
        (guide.reconnected && (!result.ok || guide.leftStopped)) ||
        result.connectorSetup)
    )
      context.addIssue({
        code: "custom",
        path: ["guide"],
        message: "Folder guide result is inconsistent.",
      });
    const receipt = result.connectorSetup;
    if (!receipt) return;
    const inconsistent = result.ok
      ? receipt.state !== "completed"
      : receipt.state === "completed" ||
        result.error !== receipt.code ||
        (result.connectorAttempt !== undefined &&
          (receipt.connectorAttempt === undefined ||
            result.connectorAttempt.method !==
              receipt.connectorAttempt.method ||
            result.connectorAttempt.requestId !==
              receipt.connectorAttempt.requestId ||
            result.connectorAttempt.operationId !==
              receipt.connectorAttempt.operationId ||
            result.connectorAttempt.outcome !==
              receipt.connectorAttempt.outcome));
    if (inconsistent)
      context.addIssue({
        code: "custom",
        path: ["connectorSetup"],
        message: "Connector setup result is inconsistent.",
      });
  });

// Decode at the boundary without adding fields to the stored or wire result.
export const ProductConfigurationReceiptSchema =
  ProductConfigurationResultSchema.transform((result) => {
    const effect = configurationEffect(result);
    return result.ok
      ? { kind: "applied" as const, effect, result }
      : { kind: "refused" as const, effect, result };
  });

export function configurationEffect(
  result: z.infer<typeof ProductConfigurationResultSchema>,
): CommandEffect {
  if (result.guide?.state === "unknown") return "unknown";
  if (result.connectorSetup?.state === "unknown") return "unknown";
  if (!result.ok) {
    if (result.connectorAttempt?.outcome === "unknown") return "unknown";
    return effects.get(result.error) ?? "unknown";
  }
  return "applied";
}
