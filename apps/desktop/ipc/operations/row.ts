import { historicalKinds, historicalCodes } from "./historical.ts";
import { z } from "zod";
import { mappedOperationCodes } from "./outcomes.ts";
import { operationKinds } from "./kinds.ts";
import { NativeRefusalReasonSchema } from "./refusal.ts";

export const operationSources = [
  "ChatGPT",
  "Claude",
  "Setup",
  "You",
  "Codex",
] as const;
export const operationOutcomes = [
  "done",
  "refused",
  "failed",
  "unknown",
  "pending",
] as const;
const unrepresentable = "[unrepresentable]";
// Bound untrusted input before scanning; display limits include the ellipsis.
function ownerText(
  value: unknown,
  limit: number,
  relativePath = false,
): string {
  if (typeof value !== "string" || value.length > 16384) return unrepresentable;
  const text = value.replace(/[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/gu, "");
  if (!text || /\p{Cs}/u.test(text)) return unrepresentable;
  if (
    relativePath &&
    text !== "." &&
    (text.startsWith("/") ||
      text.includes("\\") ||
      text.split("/").some((part) => !part || part === "." || part === ".."))
  )
    return unrepresentable;
  return text.length <= limit
    ? text
    : text.slice(0, limit - 1).replace(/\p{Cs}$/u, "") + "…";
}

export const OperationLabelSchema = z.preprocess(
  (value) => ownerText(value, 160),
  z.string(),
);
export const OperationTargetSchema = z.strictObject({
  workspace: OperationLabelSchema.optional(),
  // Opaque binding to owner configuration; never supplied by operation callers.
  workspaceIdentity: z
    .string()
    .length(64)
    .regex(/^[a-f0-9]{64}$/u)
    .optional(),
  relativePath: z
    .preprocess((value) => ownerText(value, 4096, true), z.string())
    .optional(),
  // Command text is never retained, including when reading older records.
  command: z
    .preprocess(
      (value) => (value === "git" ? "git" : "other"),
      z.enum(["git", "other"]),
    )
    .optional(),
  // Unmatched tool-supplied handles have no trusted metadata provenance.
  handle: z.literal("unrecognized").optional(),
  start: z.literal("unknown").optional(),
});
// Path-free native categories only; a diagnostic is never an authority grant.
export const WorkspaceReadDiagnosticSchema = z.discriminatedUnion("stage", [
  z.strictObject({
    stage: z.literal("policy"),
    reason: z.literal("policy_denied"),
  }),
  z.strictObject({
    stage: z.literal("root"),
    reason: z.enum(["unsafe_root", "os_permission_denied"]),
  }),
  z.strictObject({
    stage: z.literal("ancestor"),
    reason: z.enum(["link_not_supported", "os_permission_denied"]),
  }),
  z.strictObject({
    stage: z.literal("target"),
    reason: z.enum([
      "link_not_supported",
      "hardlink_not_supported",
      "os_permission_denied",
    ]),
  }),
]);
export const OperationMetadataSchema = z.strictObject({
  source: z.enum(operationSources),
  kind: z.enum(operationKinds),
  target: OperationTargetSchema,
  requestId: z.string().uuid().optional(),
  readDiagnostic: WorkspaceReadDiagnosticSchema.optional(),
  diagnosticBinding: z
    .string()
    .regex(/^[a-f0-9]{64}$/u)
    .optional(),
});
export const OperationOutcomeSchema = z.enum(operationOutcomes);
export const OperationDurationSchema = z.number().int().nonnegative().safe();
const OperationEntryV1Schema = z.strictObject({
  id: z.string().uuid(),
  at: z.number().int().nonnegative().safe(),
  ...OperationMetadataSchema.shape,
  source: z.enum([...operationSources, "Updater"]),
  kind: z.enum([...operationKinds, ...historicalKinds]),
  outcome: OperationOutcomeSchema,
  code: z.enum([...mappedOperationCodes, ...historicalCodes]).nullable(),
  durationMs: OperationDurationSchema,
  lifecycle: z
    .strictObject({
      id: z.string().uuid(),
      phase: z.enum(["started", "observed"]),
    })
    .optional(),
});
// V2 deliberately carries only bounded identities and observed facts. Command
// text and process output require the separately qualified redaction boundary.
const ExecutionIdentifierSchema = z
  .string()
  .regex(/^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$/u);
export const OperationReferenceSchema = z.strictObject({
  owner: z.enum(["computer.process", "computer.mutation", "release"]),
  operationId: ExecutionIdentifierSchema,
  buildId: ExecutionIdentifierSchema.max(120),
  runtimeId: ExecutionIdentifierSchema.max(120),
  // Added for host-lifetime observation; older history has no such binding.
  backendGeneration: ExecutionIdentifierSchema.max(120).optional(),
  binding: z.enum(["requested", "accepted"]),
});
export type OperationReference = z.infer<typeof OperationReferenceSchema>;
const CleanupSchema = z.enum(["pending", "confirmed", "unverified"]);
// Local-only excerpts arrive from the Go filter; closed states prohibit text
// on withheld/unavailable values. The display boundary checks bytes and control
// characters again and never treats these fields as support-export metadata.
const AuditTextSchema = z
  .string()
  .refine(
    (value) =>
      value.length <= 2048 &&
      new TextEncoder().encode(value).length <= 2048 &&
      !/[\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}]/u.test(
        value.replaceAll("\n", "").replaceAll("\t", ""),
      ),
  );
const AuditExcerptSchema = z.discriminatedUnion("state", [
  z.strictObject({
    state: z.literal("filtered"),
    text: AuditTextSchema.optional(),
  }),
  z.strictObject({
    state: z.literal("filtered-truncated"),
    text: AuditTextSchema,
  }),
  z.strictObject({
    state: z.literal("withheld"),
    reason: z.enum([
      "invalid_utf8",
      "source_too_large",
      "ambiguous_control",
      "inline_body",
      "entry_limit",
    ]),
  }),
  z.strictObject({
    state: z.literal("unavailable"),
    reason: z.enum([
      "filter_failed",
      "filter_unavailable",
      "source_incomplete",
    ]),
  }),
]);
export const AuditDetailsSchema = z.strictObject({
  command: AuditExcerptSchema,
  stdout: AuditExcerptSchema,
  stderr: AuditExcerptSchema,
});
const OperationEntryV2Schema = OperationEntryV1Schema.extend({
  schema: z.literal("farol.operation/2"),
  // Terminal observations can arrive without a measured duration.
  durationMs: OperationDurationSchema.nullable(),
  operationRef: OperationReferenceSchema.nullable(),
  subjectRef: OperationReferenceSchema.nullable(),
  timing: z
    .strictObject({
      requestedAt: OperationDurationSchema,
      startedAt: OperationDurationSchema.nullable(),
      endedAt: OperationDurationSchema.nullable(),
    })
    .nullable(),
  exit: z
    .discriminatedUnion("kind", [
      z.strictObject({
        kind: z.literal("code"),
        value: z.number().int().min(0).max(255),
      }),
      z.strictObject({
        kind: z.literal("signal"),
        value: z.number().int().min(1).max(128),
      }),
    ])
    .nullable(),
  executionFacts: z
    .strictObject({
      mode: z.enum(["workspace", "full"]).optional(),
      rootWaited: z.boolean(),
      outputDrained: z.boolean(),
      groupCleanup: CleanupSchema,
      descendantCleanup: CleanupSchema,
      timedOut: z.boolean(),
      authorityLost: z.boolean(),
    })
    .nullable(),
  nativeRefusalReason: z
    .preprocess(
      (value) =>
        NativeRefusalReasonSchema.safeParse(value).success
          ? value
          : "unclassified",
      NativeRefusalReasonSchema,
    )
    .optional(),
  auditDetails: AuditDetailsSchema.optional(),
}).refine(
  (entry) =>
    entry.nativeRefusalReason === undefined ||
    (entry.code === "PROCESS_NATIVE_REFUSED" && entry.outcome === "refused"),
  "Native diagnostics require a native refusal",
);
// strict V1 prevents unknown future schema versions from being read as V1.
export const OperationEntrySchema = z
  .union([OperationEntryV1Schema, OperationEntryV2Schema])
  .refine(
    (entry) =>
      (entry.readDiagnostic === undefined &&
        entry.diagnosticBinding === undefined) ||
      (entry.readDiagnostic !== undefined &&
        entry.kind === "computer_workspace_read" &&
        entry.outcome === "refused" &&
        entry.code === "WORKSPACE_PATH_REFUSED" &&
        entry.requestId !== undefined &&
        entry.diagnosticBinding !== undefined),
    "Read diagnostics require a correlated refused workspace read",
  );
export type OperationEntry = z.infer<typeof OperationEntrySchema>;
