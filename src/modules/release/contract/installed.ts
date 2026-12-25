import { z } from "zod";

// Recovery of an interrupted download reports why it kept the download's files.
// Each is an unresolved outcome that keeps the update fenced, like an UNKNOWN
// code, though its spelling has no UNKNOWN in it.
export const unresolvedStageCodes: readonly string[] = [
  "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
  "UPDATE_DOWNLOAD_STAGE_CHANGED",
  "UPDATE_DOWNLOAD_STAGE_DISPLACED",
];
const unresolvedCodes: ReadonlySet<string> = new Set(unresolvedStageCodes);

/**
 * The predicate every layer above the release module asks to tell an unresolved
 * update outcome from a known failure: any `UNKNOWN` code and the stage codes
 * above. The release domain owns the same rule for the updater, which a
 * contract may not be imported by; a parity test pins the two together.
 */
export function updateOutcomeUnresolved(
  code: string | null | undefined,
): boolean {
  return (
    typeof code === "string" &&
    (code.includes("UNKNOWN") || unresolvedCodes.has(code))
  );
}

const Code = z.string().regex(/^[A-Z][A-Z0-9_]{0,100}$/u);
// Missing projection in a transitional caller must be treated as OFF.
export const AutomaticUpdatePreferenceSchema = z.discriminatedUnion("status", [
  z.strictObject({
    status: z.literal("confirmed"),
    enabled: z.boolean(),
    scope: z.literal("download-and-install").optional(),
  }),
  z.strictObject({
    status: z.enum(["blocked", "unknown"]),
    enabled: z.literal(false),
    code: Code,
  }),
]);
export type AutomaticUpdatePreference = z.infer<
  typeof AutomaticUpdatePreferenceSchema
>;
export const AutomaticUpdatePreferenceResultSchema = z.discriminatedUnion(
  "status",
  [
    z.strictObject({
      status: z.literal("confirmed"),
      enabled: z.boolean(),
      scope: z.literal("download-and-install").optional(),
    }),
    z.strictObject({ status: z.enum(["refused", "unknown"]), code: Code }),
  ],
);
export type AutomaticUpdatePreferenceResult = z.infer<
  typeof AutomaticUpdatePreferenceResultSchema
>;
const InstallOnQuitConfirmed = z.strictObject({
  status: z.literal("confirmed"),
  scope: z.literal("install-on-normal-quit"),
  enabled: z.boolean(),
});
export const InstallOnQuitPreferenceSchema = z.discriminatedUnion("status", [
  InstallOnQuitConfirmed,
  z.strictObject({
    status: z.enum(["blocked", "unknown"]),
    enabled: z.literal(false),
    code: Code,
  }),
]);
export type InstallOnQuitPreference = z.infer<
  typeof InstallOnQuitPreferenceSchema
>;
export const InstallOnQuitPreferenceResultSchema = z.discriminatedUnion(
  "status",
  [
    InstallOnQuitConfirmed,
    z.strictObject({ status: z.enum(["refused", "unknown"]), code: Code }),
  ],
);
export type InstallOnQuitPreferenceResult = z.infer<
  typeof InstallOnQuitPreferenceResultSchema
>;
export const NormalQuitUpdateRequestSchema = z.strictObject({
  kind: z.literal("ordinary-quit"),
  deadlineAt: z.number().int().nonnegative().max(Number.MAX_SAFE_INTEGER),
});
export type NormalQuitUpdateRequest = z.infer<
  typeof NormalQuitUpdateRequestSchema
>;
export const NormalQuitApplyContextSchema =
  NormalQuitUpdateRequestSchema.extend({
    relaunch: z.literal(false),
    requestQuit: z.literal(false),
  });
export type NormalQuitApplyContext = z.infer<
  typeof NormalQuitApplyContextSchema
>;
export const NormalQuitUpdateReceiptSchema = z.discriminatedUnion("status", [
  z.strictObject({ status: z.literal("accepted"), relaunch: z.literal(false) }),
  z.strictObject({
    status: z.enum(["skipped", "blocked", "unknown"]),
    code: Code,
  }),
]);
export type NormalQuitUpdateReceipt = z.infer<
  typeof NormalQuitUpdateReceiptSchema
>;
export const NormalQuitUpdateStateSchema = z.discriminatedUnion("status", [
  z.strictObject({ status: z.literal("idle") }),
  z.strictObject({
    status: z.literal("pending"),
    deadlineAt: NormalQuitUpdateRequestSchema.shape.deadlineAt,
  }),
  z.strictObject({
    status: z.literal("settled"),
    deadlineAt: NormalQuitUpdateRequestSchema.shape.deadlineAt,
    receipt: NormalQuitUpdateReceiptSchema,
  }),
]);
export type NormalQuitUpdateState = z.infer<typeof NormalQuitUpdateStateSchema>;
const PreferenceProjection = {
  automaticUpdatePreference: AutomaticUpdatePreferenceSchema.optional(),
  installOnQuitPreference: InstallOnQuitPreferenceSchema.optional(),
};
export const UpdateNoticeSchema = z.strictObject({
  key: z.string().min(1).max(256),
  seen: z.boolean(),
  blockedBy: Code.nullable(),
});
export const UpdateDownloadProgressSchema = z.discriminatedUnion("stage", [
  z
    .strictObject({
      stage: z.literal("transferring"),
      receivedBytes: z.number().int().nonnegative().max(2_147_483_648),
      totalBytes: z.number().int().positive().max(2_147_483_648),
    })
    .refine((value) => value.receivedBytes <= value.totalBytes),
  z.strictObject({ stage: z.literal("verifying") }),
]);
export const InstalledUpdateViewSchema = z.discriminatedUnion("phase", [
  z.strictObject({
    ...PreferenceProjection,
    phase: z.literal("unavailable"),
    code: Code,
  }),
  z.strictObject({
    ...PreferenceProjection,
    phase: z.literal("idle"),
    checkedAt: z.number().nonnegative().nullable(),
    rollbackVersion: z.string().max(128).optional(),
    blockedBy: Code.optional(),
  }),
  z.strictObject({
    ...PreferenceProjection,
    phase: z.literal("recovery"),
    version: z.string().max(128),
    blockedBy: Code.nullable(),
  }),
  z.strictObject({
    ...PreferenceProjection,
    phase: z.literal("checking"),
  }),
  z.strictObject({
    ...PreferenceProjection,
    phase: z.literal("downloading"),
    progress: UpdateDownloadProgressSchema.optional(),
  }),
  z.strictObject({
    ...PreferenceProjection,
    phase: z.literal("available"),
    version: z.string().max(128),
    deferred: z.boolean(),
    notes: z.string().max(4096).optional(),
    notice: UpdateNoticeSchema.optional(),
  }),
  z.strictObject({
    ...PreferenceProjection,
    phase: z.literal("ready"),
    version: z.string().max(128),
    deferred: z.boolean(),
    blockedBy: Code.nullable(),
    installsByItself: z.boolean().optional(),
    notes: z.string().max(4096).optional(),
    notice: UpdateNoticeSchema.optional(),
  }),
  z.strictObject({
    ...PreferenceProjection,
    phase: z.literal("applying"),
    version: z.string().max(128),
  }),
  z
    .strictObject({
      ...PreferenceProjection,
      phase: z.literal("failed"),
      code: Code,
      recoveryRequired: z.boolean(),
      retryAt: z.number().int().nonnegative().optional(),
      notice: UpdateNoticeSchema.optional(),
      rollbackVersion: z.string().max(128).optional(),
    })
    .refine(
      (view) => !view.recoveryRequired || view.rollbackVersion === undefined,
    ),
]);
export type InstalledUpdateView = z.infer<typeof InstalledUpdateViewSchema>;

// Only known, transient admission refusals may be cleared by an explicit
// check. The next Restart still has to acquire every live admission fence.
// Unknown browser/release state and unclassified codes remain fail-closed.
const recheckableAdmissionBlocks = new Set([
  "UPDATE_CONNECTOR_ACTIVE",
  "UPDATE_TASK_ROUTE_NEEDS_DRAIN",
  "UPDATE_BROWSER_OPEN",
  "UPDATE_BROWSER_BUSY",
  "UPDATE_BROWSER_DRAFT",
  "UPDATE_WORK_PENDING",
  // Raised before admission or any helper: a fresh read of the fence is safe.
  "UPDATE_RESTORE_NOT_READY",
]);

export function canRecheckUpdateAdmission(code: string): boolean {
  return recheckableAdmissionBlocks.has(code);
}

/** The browser's state is not an outcome of the updater, for all its spelling. */
export const UPDATE_BROWSER_STATE_UNKNOWN = "UPDATE_BROWSER_STATE_UNKNOWN";

/** A block that precedes installer dispatch, which the timer passes by itself:
 * `retryable` of domain/update/refusal.go. Any other one is final. */
export function updateBlockRepeats(code: string): boolean {
  return (
    canRecheckUpdateAdmission(code) || code === UPDATE_BROWSER_STATE_UNKNOWN
  );
}

const retiredInstalledUpdateCommand = z.object({
  kind: z.enum(["recover", "rollback"]),
});
// Classification only. Retired commands never grant an update effect, even if
// an older renderer includes fields that the current command schema rejects.
export function isRetiredInstalledUpdateCommand(value: unknown): boolean {
  return retiredInstalledUpdateCommand.safeParse(value).success;
}

export const InstalledUpdateCommandSchema = z.discriminatedUnion("kind", [
  z.strictObject({
    kind: z.literal("restart-confirmed"),
    version: z.string().min(1).max(128),
  }),
  z.strictObject({
    kind: z.enum(["status", "check", "download", "skip", "later", "restart"]),
  }),
  z.strictObject({
    kind: z.literal("set-automatic-update-preference"),
    enabled: z.boolean(),
    scope: z.literal("download-and-install").optional(),
  }),
  z.strictObject({
    kind: z.literal("set-install-on-quit-preference"),
    enabled: z.boolean(),
  }),
  z.strictObject({
    kind: z.literal("notice-seen"),
    noticeKey: z.string().min(1).max(256),
  }),
]);
export type InstalledUpdateCommand = z.infer<
  typeof InstalledUpdateCommandSchema
>;
