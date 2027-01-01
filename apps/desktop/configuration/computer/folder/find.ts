import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../../ipc/configuration/contract";
import type {
  FolderListAnswer,
  FolderSearchAnswer,
} from "../../../bridge/wire";
import { lost, type FolderResults, type LinkPorts } from "./link";

export function createFind(
  ports: Pick<LinkPorts, "configurationFailure">,
  link: Pick<FolderResults, "ask" | "ok">,
) {
  const { ask, ok } = link;

  async function find(
    command: Extract<
      ProductConfigurationCommand,
      { kind: "computer.list-workspace" | "computer.search-workspace" }
    >,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "computer.list-workspace": {
        const listed = await ask<FolderListAnswer>(
          "list",
          {
            workspaceId: command.workspaceId,
            relativePath: command.relativePath,
          },
          lost.read,
        );
        if (listed.failure) return listed.failure;
        return ok({
          kind: "computer.workspace-list",
          workspaceId: command.workspaceId,
          relativePath: command.relativePath,
          entries: listed.answer.entries as string[],
          truncated: listed.answer.truncated,
        });
      }
      case "computer.search-workspace": {
        try {
          const found = await ask<FolderSearchAnswer>(
            "search",
            {
              workspaceId: command.workspaceId,
              relativePath: command.relativePath,
              pattern: command.pattern,
            },
            lost.read,
          );
          if (found.failure) return found.failure;
          return ok({
            kind: "computer.workspace-search",
            workspaceId: command.workspaceId,
            relativePath: command.relativePath,
            pattern: command.pattern,
            matches: found.answer.matches.map((match) => ({
              ...match,
              line: Number(match.line),
            })),
            resultLimited: found.answer.resultLimited,
            scanLimited: found.answer.scanLimited,
          });
        } catch {
          // An answer the window cannot show is a failed read.
          return ports.configurationFailure(lost.read);
        }
      }
    }
  }

  return find;
}
