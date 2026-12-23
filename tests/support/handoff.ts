import {
  type HandoffRequest,
  type PersistentCodexHandoff,
} from "../../src/modules/chat/app/service/codex";
import {
  describeTaskModels,
  resolveTaskModel,
  type TaskExecutionSettings,
} from "../../src/pkg/owner-config/contract";

type Handoff = PersistentCodexHandoff;

// The handoff as a caller with a granted task policy asks it: with the model
// that policy resolves, bound to the policy's digest.
export function modelBoundHandoff(
  handoff: Handoff,
  grant: Readonly<{ tasks: TaskExecutionSettings; configSha256: string }>,
) {
  return {
    models: async () =>
      describeTaskModels(
        grant.tasks,
        "codex",
        await handoff.readModels("workspace", true),
      ),
    create: async (
      input: Omit<
        HandoffRequest,
        "model" | "reasoningEffort" | "modelBinding"
      > & { model?: string; effort?: string },
      context: Parameters<Handoff["create"]>[1] = {},
    ) => {
      const { model, effort, ...asked } = input;
      const resolved = resolveTaskModel(
        grant.tasks,
        {
          ...(model === undefined ? {} : { model }),
          ...(effort === undefined ? {} : { effort }),
        },
        ["codex"],
      );
      if (resolved.status !== "ready") throw Error("TASK_MODEL_UNRESOLVED");
      return handoff.create(
        {
          ...asked,
          model: resolved.selection.model,
          ...(resolved.selection.effort === undefined
            ? {}
            : { reasoningEffort: resolved.selection.effort }),
          modelBinding: {
            selection: resolved.selection,
            configSha256: grant.configSha256,
          },
        },
        context,
      );
    },
    message: (input: Parameters<Handoff["message"]>[0]) =>
      handoff.message(input),
    continue: (
      input: Parameters<Handoff["continue"]>[0],
      context: Parameters<Handoff["continue"]>[1] = {},
    ) => handoff.continue(input, context),
  };
}
