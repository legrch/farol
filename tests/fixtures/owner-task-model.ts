// The model a saved policy selects, as the desktop resolved it before Go did. No
// product code calls it: tests compare the answers of Go with it.
import { createHash } from "node:crypto";

import {
  taskPolicyIdentity,
  TaskExecutionSettingsSchema,
  TaskSelectionRequestSchema,
  type ResolvedTaskModel,
  type TaskExecutionSettings,
  type TaskSelectionRequest,
} from "../../apps/desktop/engine/bridge/task/settings";

export type TaskModelResolution =
  | Readonly<{ status: "ready"; selection: ResolvedTaskModel }>
  | Readonly<{
      status:
        | "config-missing"
        | "config-invalid"
        | "selection-invalid"
        | "harness-missing"
        | "harness-unsupported"
        | "model-missing";
    }>;

/** Config lists choices; only compiled implementations can execute a harness. */
export function resolveTaskModel(
  config: unknown,
  requested: unknown,
  supportedHarnesses: readonly string[],
): TaskModelResolution {
  if (config === undefined || config === null)
    return { status: "config-missing" };
  const parsed = TaskExecutionSettingsSchema.safeParse(config);
  if (!parsed.success) return { status: "config-invalid" };
  const request = TaskSelectionRequestSchema.safeParse(requested);
  if (!request.success) return { status: "selection-invalid" };
  const harness = request.data.harness ?? parsed.data.defaultHarness;
  if (!Object.hasOwn(parsed.data.harnesses, harness))
    return { status: "harness-missing" };
  if (!supportedHarnesses.includes(harness))
    return { status: "harness-unsupported" };
  const entry = parsed.data.harnesses[harness]!;
  const modelAlias = request.data.model ?? entry.defaultModel;
  if (!Object.hasOwn(entry.models, modelAlias))
    return { status: "model-missing" };
  const model = entry.models[modelAlias]!;
  const effort = request.data.effort ?? model.defaultEffort;
  return {
    status: "ready",
    selection: Object.freeze({
      harness,
      modelAlias,
      model: model.model,
      ...(effort === undefined ? {} : { effort }),
    }),
  };
}

// This registry describes implemented transports, never permitted model names.
export const IMPLEMENTED_TASK_HARNESSES = Object.freeze(["codex"]);

export type ResolvedOwnerTaskModel =
  | Readonly<{
      status: "ready";
      configSha256: string;
      selection: ResolvedTaskModel;
      tasks: TaskExecutionSettings;
    }>
  | Exclude<TaskModelResolution, { status: "ready" }>;

/** Resolve one snapshot of the tasks section in the existing settings container. */
export function resolveOwnerTaskModel(
  settings: Readonly<{ tasks?: unknown }>,
  requested: TaskSelectionRequest = {},
): ResolvedOwnerTaskModel {
  const resolved = resolveTaskModel(
    settings.tasks,
    requested,
    IMPLEMENTED_TASK_HARNESSES,
  );
  if (resolved.status !== "ready") return resolved;
  const tasks = TaskExecutionSettingsSchema.parse(settings.tasks);
  return Object.freeze({
    status: "ready",
    selection: resolved.selection,
    tasks,
    configSha256: createHash("sha256")
      .update(taskPolicyIdentity(tasks), "utf8")
      .digest("hex"),
  });
}
