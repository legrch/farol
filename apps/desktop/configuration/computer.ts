import type { ReadonlyComputerCallResponse } from "../../../src/modules/computer/contract/readonly-computer-contract";
import path from "node:path";

import type { ProductConfigurationService } from "./product";

import {
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type { AuthorityCommands } from "./authority";
import type { createFolderCommands } from "./folder";

export type ComputerConfigurationCommand = Extract<
  ProductConfigurationCommand,
  { kind: `computer.${string}` }
>;

type PublishedVerificationOutput = Extract<
  ReadonlyComputerCallResponse,
  { ok: true }
>["value"]["output"];
export type ConfigurationComputerPorts = Readonly<{
  configuration: () => ProductConfigurationService | null;
  configurationFailure: (
    error: Extract<ProductConfigurationResult, { ok: false }>["error"],
    connectorAttempt?: Extract<
      ProductConfigurationResult,
      { ok: false }
    >["connectorAttempt"],
  ) => ProductConfigurationResult;
  folders: Pick<
    ReturnType<typeof createFolderCommands>,
    "configureAdmittedFolder"
  >;
  authority: AuthorityCommands;
}>;

export function createConfigurationComputer(
  ports: ConfigurationComputerPorts,
): Readonly<{
  configureAdmittedComputer: (
    command: ComputerConfigurationCommand,
  ) => Promise<ProductConfigurationResult>;
}> {
  const { configuration, configurationFailure, folders, authority } = ports;

  async function configureAdmittedComputer(
    command: ComputerConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    if (!configuration()) return configurationFailure("SETTINGS_UNAVAILABLE");
    switch (command.kind) {
      case "computer.rename":
        return authority.change(command, "rename", { name: command.name });
      case "computer.remove-workspace":
        return authority.change(command, "remove", {
          workspaceId: command.workspaceId,
        });
      case "computer.update-exclusions": {
        const snapshot = configuration()!.snapshot();
        const workspace =
          snapshot.status === "ready"
            ? snapshot.settings.computer.workspaces.find(
                (candidate) => candidate.workspaceId === command.workspaceId,
              )
            : undefined;
        if (!workspace) return configurationFailure("WORKSPACE_NOT_FOUND");
        return authority.change(command, "exclude", {
          workspaceId: workspace.workspaceId,
          excludedPaths: command.excludedPaths.map((relative) =>
            path.join(workspace.root, ...relative.split("/")),
          ),
        });
      }
      case "computer.update-access":
        return authority.change(command, "access", {
          workspaceId: command.workspaceId,
          access: command.access,
        });
      case "computer.update-git-history":
        return authority.change(command, "history", {
          workspaceId: command.workspaceId,
          approved: command.approved,
        });
      case "computer.update-commands":
        return authority.change(command, "commands", {
          commands: command.commands,
        });
      case "computer.update-file-policy":
        return authority.change(command, "policy", {
          filePolicy: command.filePolicy,
        });
      case "computer.choose-workspace":
      case "computer.add-workspace":
      case "computer.check-folder":
      case "computer.verify-workspace":
      case "computer.list-workspace":
      case "computer.search-workspace":
      case "computer.prepare-workspace-edit":
      case "computer.apply-workspace-edit":
      case "computer.observe-workspace-edit":
      case "computer.ack-workspace-edit":
      case "computer.cancel-workspace-edit":
        return folders.configureAdmittedFolder(command);
    }
    return configurationFailure("SETTINGS_INPUT_INVALID");
  }

  return Object.freeze({ configureAdmittedComputer });
}
