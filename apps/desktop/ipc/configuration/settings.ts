import { z } from "zod";
import { NativeRefusalReasonSchema } from "../operations/refusal.ts";
import { CanonicalTimestampSchema, IdentifierSchema } from "./scalar.ts";
import {
  ApprovedProductWorkspaceSchema,
  PendingWorkspaceEditDeliverySchema,
} from "./workspace.ts";
import { CodexHostSelectionSchema, CodexTaskSelectionSchema } from "./codex.ts";
import { ClaudeGrantSchema } from "./claude.ts";
import {
  SecureMcpAppSelectionSchema,
  ConnectorTunnelIdSchema,
  DefaultSecureMcpConnector,
  SecureMcpConnectorSchema,
} from "./connector.ts";
import { SetupReadinessSchema, SetupStepIdSchema } from "./setup.ts";

export const ComputerCommandsSchema = z.enum([
  "none",
  "verification",
  "workspace",
  "full",
]);

export const ProductGeneralSettingsSchema = z.strictObject({
  openAtLaunch: z.enum(["home", "browser", "computer", "activity", "settings"]),
  sidebarDefault: z.enum(["full", "rail"]),
  activityDetail: z.enum(["summary", "technical"]),
});

export const ProductSettingsSchema = z.strictObject({
  schema: z.literal(1),
  revision: z.number().int().positive(),
  general: ProductGeneralSettingsSchema,
  // Human-editable model policy lives in this existing document. Validate the
  // subsection at resolution so a malformed task policy cannot disable Computer.
  tasks: z.unknown().optional(),
  computer: z
    .strictObject({
      computerId: IdentifierSchema,
      generation: z.number().int().positive(),
      name: z.string().trim().min(1).max(80),
      commands: ComputerCommandsSchema.default("none"),
      commandGeneration: z.number().int().nonnegative().optional(),
      // Missing is the historical protected-files policy, never implicit consent.
      filePolicy: z.enum(["", "approved-roots-v1"]).optional(),
      workspaces: z.array(ApprovedProductWorkspaceSchema).max(64),
      pendingEdit: PendingWorkspaceEditDeliverySchema.nullable().default(null),
    })
    .superRefine((computer, context) => {
      for (const [index, workspace] of computer.workspaces.entries()) {
        if (
          workspace.continuity !== undefined &&
          workspace.continuity.computerId !== computer.computerId
        )
          context.addIssue({
            code: "custom",
            path: ["workspaces", index, "continuity", "computerId"],
            message: "continuity computer does not match owner Settings",
          });
      }
    }),
  nativeHosts: z
    .strictObject({
      generation: z.number().int().positive(),
      codex: CodexHostSelectionSchema.nullable(),
      taskRoute: CodexTaskSelectionSchema.nullable().default(null),
    })
    .default({ generation: 1, codex: null, taskRoute: null }),
  connectors: z
    .strictObject({
      secureMcp: SecureMcpConnectorSchema,
      claude: ClaudeGrantSchema.optional(),
    })
    .default({ secureMcp: DefaultSecureMcpConnector }),
  setup: z.strictObject({
    journey: z
      .strictObject({
        currentStep: SetupStepIdSchema,
        dismissed: z.boolean(),
      })
      .default({ currentStep: "chatgpt", dismissed: false }),
    chatgpt: SetupReadinessSchema.extend({
      observedAt: CanonicalTimestampSchema.optional(),
    }),
    computer: SetupReadinessSchema,
    connect: SetupReadinessSchema.omit({ verified: true }),
    hosts: SetupReadinessSchema,
    verify: SetupReadinessSchema,
  }),
});

const Decimal = z
  .string()
  .regex(/^(0|[1-9][0-9]{0,19})$/u)
  .refine(
    (value) =>
      value.length < 20 ||
      (value.length === 20 && value <= "18446744073709551615"),
  );

export const SettingsAssessmentSchema = z.strictObject({
  buildId: z.string().min(1).max(256),
  runtimeCurrent: z.boolean(),
  confirmed: z.boolean(),
  selectedApp: SecureMcpAppSelectionSchema.shape.name.optional(),
  connectorUncertain: z.boolean(),
  recovery: z
    .strictObject({
      generation: Decimal,
      revision: Decimal,
      tunnelId: ConnectorTunnelIdSchema.optional(),
    })
    .optional(),
  folders: z
    .array(
      z.strictObject({
        workspaceId: IdentifierSchema,
        checked: z.boolean(),
        readCandidate: z.boolean(),
      }),
    )
    .max(64),
  taskReady: z.boolean(),
  holds: z.strictObject({
    ordinary: z.boolean(),
    recovering: z.boolean(),
    checking: z.boolean(),
    chat: z.boolean(),
  }),
});

export const ProductConfigurationSnapshotSchema = z
  .discriminatedUnion("status", [
    z.strictObject({
      status: z.literal("ready"),
      settings: ProductSettingsSchema,
      assessment: SettingsAssessmentSchema.optional(),
      sequence: Decimal.optional(),
      engineGeneration: z.number().int().positive().optional(),
      folderSet: z
        .strictObject({
          identified: z.uint32(),
          exclusions: z.uint32(),
          folderLimit: z.uint32(),
          exclusionLimit: z.uint32(),
          addLimit: z.uint32(),
          commandsReady: z.boolean(),
          commandChoices: z.array(z.enum(["none", "workspace", "full"])),
          shellRefusal: NativeRefusalReasonSchema.optional(),
        })
        .optional(),
      steps: z
        .strictObject({
          signin: z.boolean(),
          folders: z.boolean(),
          connection: z.boolean(),
          attachment: z.boolean(),
        })
        .optional(),
      // Farol's own check of an unknown file outcome, as it stands now. It is
      // never saved.
      folderCheck: z
        .enum(["checking", "waiting", "failed", "stop-unconfirmed"])
        .optional(),
      // What became of an earlier connection's client that a Stop or a start
      // waited for, as Go says it now. It is never saved.
      earlierClient: z.enum(["closing", "open", "closed"]).optional(),
      // Access was taken away and saved, and the earlier one could not be
      // recorded as ended. Go says it until its core ends; it is never saved.
      // A change that is not known as saved holds the access until the owner's
      // next one.
      accessHeld: z
        .enum([
          "SETTINGS_SAVED_ACCESS_HELD",
          "SETTINGS_SAVED_ACCESS_UNPROVEN",
          "SETTINGS_CHANGE_NOT_SAVED",
        ])
        .optional(),
      // What the change that is not known as saved leaves allowed, where that
      // is one thing: a folder, or the right to write in it. It is never saved.
      accessStays: z
        .strictObject({
          allowed: z.enum(["folder", "writing"]),
          folder: z.string().min(1).max(120),
        })
        .optional(),
      // Go no longer starts the lost connection again by itself. It is never
      // saved.
      keepsStopping: z.literal(true).optional(),
      connectionStep: z
        .enum([
          "discovery",
          "stop",
          "credential-admission",
          "credentials",
          "connection-admission",
          "connection",
          "saved-connection",
          "repair",
          "health",
          "saved-health",
          "complete",
        ])
        .optional(),
      connectionOutcome: z.enum(["done", "refused", "unknown"]).optional(),
    }),
    z.strictObject({
      status: z.literal("error"),
      error: z.enum([
        "SETTINGS_CORRUPT",
        "CONFIG_RENAME_REQUIRED",
        "SETTINGS_UNSAFE",
        // No file was there, and no engine has shown settings since.
        "SETTINGS_NOT_FOUND",
        "SETTINGS_READ_FAILED",
      ]),
    }),
  ])
  .refine((value) => {
    if (value.status !== "ready") return true;
    const { assessment, sequence, engineGeneration, settings } = value;
    if (!assessment)
      return sequence === undefined && engineGeneration === undefined;
    return (
      sequence !== undefined &&
      engineGeneration !== undefined &&
      // What a retry may claim is the key change of this very document.
      (!assessment.recovery ||
        (assessment.recovery.revision === String(settings.revision) &&
          assessment.recovery.generation ===
            String(settings.connectors.secureMcp.generation))) &&
      assessment.folders.length === settings.computer.workspaces.length &&
      assessment.folders.every(
        (row, i) =>
          row.workspaceId === settings.computer.workspaces[i]?.workspaceId,
      )
    );
  });
