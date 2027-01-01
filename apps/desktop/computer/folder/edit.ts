import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../ipc/configuration/contract";
import type { FolderMutationAnswer } from "../../engine/bridge/wire";
import { editMillis, lost, type FolderResults } from "./link";
import { mutation } from "./evidence";

export function createEdit(link: Pick<FolderResults, "ask" | "ok">) {
  const { ask, ok } = link;

  function editResult(
    reply: Awaited<ReturnType<typeof ask<FolderMutationAnswer>>>,
  ): ProductConfigurationResult {
    const answer = reply.failure ? reply.reply?.answer : reply.answer;
    const result = reply.failure ?? ok(mutation(reply.answer.mutation!));
    return answer?.offered === undefined
      ? result
      : { ...result, offered: answer.offered };
  }

  async function edit(
    command: Extract<
      ProductConfigurationCommand,
      {
        kind: "computer.observe-workspace-edit" | "computer.ack-workspace-edit";
      }
    >,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "computer.observe-workspace-edit": {
        const observed = await ask<FolderMutationAnswer>(
          "observe",
          {
            operationId: command.operationId,
            deadlineMillis: String(Date.now() + editMillis - 1000),
          },
          lost.edit,
          editMillis,
        );
        return editResult(observed);
      }
      case "computer.ack-workspace-edit": {
        const acknowledged = await ask(
          "acknowledge",
          {
            operationId: command.operationId,
            deadlineMillis: String(Date.now() + editMillis - 1000),
          },
          lost.edit,
          editMillis,
        );
        return acknowledged.failure ?? ok();
      }
    }
  }
  return edit;
}
