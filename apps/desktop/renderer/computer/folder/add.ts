import type { Begin, Command } from "../../kit/steps";

// The settings notification can start a newer read before Add answers.
// Keep the selection on this command, without replacing that read's evidence.
export const addFolder: Begin<Command<"computer.add-workspace">> = () => ({
  settle({ outcome, evidence }, result) {
    const { snapshot } = outcome.result;
    if (
      result.state !== "applied" ||
      evidence?.kind !== "computer.workspace-selection" ||
      snapshot.status !== "ready"
    )
      return null;
    return {
      ends: {
        ...result,
        addedFolder: {
          workspaceId: evidence.workspaceId,
          revision: evidence.revision,
        },
      },
    };
  },
});
