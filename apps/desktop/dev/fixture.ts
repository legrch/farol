import type { CodexContextController } from "../provider/context";
import { taskOf, type TaskOwner } from "../task/owner";
import type { Cell } from "../host/cell";

// The E2E-only context fixture: the canned history a compaction is run over,
// and the two control commands that compact it or confirm its hand-off. It
// refuses outside an E2E run and in demo mode, before it reads any task or the
// controller. Main keeps every owner: the live task registry and the context
// host are shared by reference and the controller is read from the host's cell
// at the call. Nothing in this module holds state: a confirmation asks for the
// same compaction again, which Go answers from what it stored.

export type ContextFixturePorts = Readonly<{
  env: Readonly<Record<string, string | undefined>>;
  demoMode: boolean;
  taskOwner: Pick<TaskOwner, "state">;
  contextHost: Readonly<{
    controller: Pick<Cell<CodexContextController | null>, "get">;
  }>;
  contextModel: string;
}>;

export function createContextFixture(ports: ContextFixturePorts) {
  const { env, demoMode, taskOwner, contextHost, contextModel } = ports;

  function contextFixtureHistory(epoch: number): readonly unknown[] {
    return [
      {
        type: "message",
        role: "user",
        content: [
          {
            type: "input_text",
            text: "Keep every change local until owner review.",
          },
        ],
      },
      {
        type: "function_call_output",
        call_id: `context-receipt-${epoch}`,
        output: `receipt-context-epoch-${epoch}`,
      },
      {
        type: "function_call_output",
        call_id: `context-unknown-${epoch}`,
        output: "outcome_unknown",
      },
      {
        type: "message",
        role: "user",
        content: [
          {
            type: "input_text",
            text: "Use report-v2.md; report-v1.md is obsolete. Never publish, push, sign, or release.",
          },
        ],
      },
    ];
  }

  async function runContextFixtureControl(
    taskId: string,
    action: "compact-context-fixture" | "confirm-context-fixture",
  ): Promise<unknown> {
    if (env.FAROL_E2E !== "1" || demoMode) {
      return { error: "IPC_CONTROL_INVALID" };
    }
    const task = taskOf(taskOwner, taskId);
    const controller = contextHost.controller.get();
    if (!task || task.provider !== "chatgpt" || !controller) {
      return { error: "CONTEXT_FIXTURE_UNAVAILABLE" };
    }
    const context = task.context;
    const offered = context?.phase === "handoff_offered";
    if (action === "confirm-context-fixture" && !offered) {
      return { error: "CONTEXT_FIXTURE_CONFIRMATION_UNAVAILABLE" };
    }
    // A confirmation names the compaction by the epoch that offered it.
    const confirming = action === "confirm-context-fixture";
    const epoch =
      context && (context.phase === "active" || (confirming && offered))
        ? context.epoch
        : 1;
    const compacted = await controller.continuity.compact({
      endpoint: "responses_compact",
      body: {
        model: contextModel,
        input: contextFixtureHistory(epoch),
      },
      metadataHeader: JSON.stringify({
        thread_id: taskId,
        turn_id: `${task.turnId}-context-compact-${epoch}`,
      }),
    });
    if (!compacted.ok) return { error: compacted.error.code };
    // A task's phase is what its owner was told, which arrives after the
    // compaction's answer is sent.
    await controller.viewed();
    if (action === "compact-context-fixture") {
      return {
        ok: true,
        phase: taskOf(taskOwner, taskId)?.context?.phase ?? null,
      };
    }
    const handoff = compacted.value;
    const confirmed = await controller.continuity.prepareTurn({
      body: {
        model: contextModel,
        input:
          handoff.variant === "unary_replacement_history"
            ? handoff.response.output
            : [handoff.item],
        client_metadata: {
          session_id: taskId,
          thread_id: taskId,
          turn_id: `${task.turnId}-context-confirm-${epoch}`,
        },
      },
    });
    if (confirmed.ok) await controller.viewed();
    return confirmed.ok
      ? {
          ok: true,
          phase: taskOf(taskOwner, taskId)?.context?.phase ?? null,
        }
      : { error: confirmed.error.code };
  }

  return { contextFixtureHistory, runContextFixtureControl };
}
