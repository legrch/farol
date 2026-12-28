import { z } from "zod";
import { BuildIdentitySchema } from "../../../../src/pkg/build-info/identity";
import { ProductConfigurationSnapshotSchema } from "../../../../src/pkg/product-settings/contract";
import {
  RuntimeStateSchema,
  EngineStateSchema,
  BrowserRouteStatusSchema,
  BrowserHistoryStateSchema,
} from "../../../../src/pkg/ipc/runtime";
import {
  ConnectionStatusViewSchema,
  ConnectionRuntimeSchema,
} from "../../ipc/computer/status";
import { ProductTasksStateSchema } from "../../../../src/modules/chat/contract/product-task";
import { WindowStateSchema } from "../../../../src/pkg/ipc/shell";
import { ChatHistoryContextSchema } from "../../../../src/pkg/ipc/history";
import type { WindowSnapshot } from "../contract/snapshot";
import { defaultNavigationShortcuts } from "../../../../src/pkg/ipc/shortcuts";
import { home } from "../navigation/home";
import { defaultSidebarPreference } from "../shell/sidebar";

// Parse only the renderer-safe projection; never retain the raw bootstrap object.
export const BootstrapProjectionSchema = z.object({
  schema: z.literal(3),
  environment: z.enum(["preview", "dev", "owner-preview"]),
  build: BuildIdentitySchema,
  configuration: ProductConfigurationSnapshotSchema,
  runtimeState: RuntimeStateSchema,
  engine: EngineStateSchema.optional(),
  engineRestarts: z.number().int().nonnegative().optional(),
  independentSession: z.boolean().optional(),
  connectionStatus: ConnectionStatusViewSchema.optional(),
  connectionRuntime: ConnectionRuntimeSchema.optional(),
  credentialRecovery: z
    .strictObject({
      generation: z.number().int().positive(),
      revision: z.number().int().positive(),
      tunnelId: z
        .string()
        .min(1)
        .max(160)
        .regex(/^[0-9A-Za-z._:-]+$/u)
        .nullable(),
    })
    .nullable()
    .optional(),
  browserRouteState: BrowserRouteStatusSchema.optional(),
  browserHistoryState: BrowserHistoryStateSchema.optional(),
  selectedTaskId: z.string().default(""),
  taskRevision: z.number().int().nonnegative(),
  tasks: ProductTasksStateSchema.shape.tasks,
  windowState: WindowStateSchema,
  chatHistoryContext: ChatHistoryContextSchema.nullable().optional(),
  settled: z.boolean().optional(),
});
export const initial: WindowSnapshot = {
  status: "starting",
  environment: "preview",
  buildId: null,
  installedVersion: null,
  configuration: null,
  tasks: { revision: 0, tasks: [] },
  activity: [],
  runtime: "starting",
  route: "loading",
  signInObservation: null,
  setupSignInReturn: null,
  update: { phase: "unavailable", code: "UPDATE_STATUS_PENDING" },
  intents: {},
  evidence: null,
  readPreview: null,
  readConversation: null,
  directChatPreview: null,
  chatHistoryContext: null,
  chatHistoryEpoch: 0,
  shortcuts: { ...defaultNavigationShortcuts },
  workspaceEditDelivery: null,
  destination: home,
  back: false,
  forward: false,
  sidebar: defaultSidebarPreference,
  overlay: "none",
  window: { focused: false, fullScreen: false, trafficLightPosition: null },
  appearance: { theme: "system", accent: "iris", font: "geist" },
  capabilities: {
    incarnation: false,
    sequence: false,
    operationQuery: "workspace-edit-only",
    overlayAcknowledgement: false,
  },
};
