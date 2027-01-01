import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../../ipc/configuration/contract";
import { createFolderLink, type LinkPorts } from "./link";
import { createChoice } from "./choose";
import { createGuide } from "./guide";
import { createFind } from "./find";
import { createEdit } from "./edit";

// Go judges and records folder commands. The desktop opens the native pickers,
// holds one edit at a time and shows the answer. Each command is asked once.

export type FolderCommand = Extract<
  ProductConfigurationCommand,
  {
    kind:
      | "computer.choose-workspace"
      | "computer.add-workspace"
      | "computer.guide-folder"
      | "computer.list-workspace"
      | "computer.search-workspace"
      | "computer.prepare-workspace-edit"
      | "computer.apply-workspace-edit"
      | "computer.observe-workspace-edit"
      | "computer.ack-workspace-edit"
      | "computer.cancel-workspace-edit";
  }
>;

export type FolderCommandPorts = Readonly<
  LinkPorts &
    Parameters<typeof createChoice>[0] &
    Parameters<typeof createGuide>[0] &
    Parameters<typeof createFind>[0] &
    Parameters<typeof createEdit>[0]
>;

export function createFolderCommands(ports: FolderCommandPorts) {
  const link = createFolderLink(ports);
  const { choose, add } = createChoice(ports, link);
  const guide = createGuide(ports);
  const find = createFind(ports, link);
  const edit = createEdit(ports, link);

  async function configureAdmittedFolder(
    command: FolderCommand,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "computer.choose-workspace":
        return choose();
      case "computer.add-workspace":
        return add(command);
      case "computer.guide-folder":
        return guide(command);
      case "computer.list-workspace":
      case "computer.search-workspace":
        return find(command);
      case "computer.prepare-workspace-edit":
      case "computer.apply-workspace-edit":
      case "computer.observe-workspace-edit":
      case "computer.ack-workspace-edit":
      case "computer.cancel-workspace-edit":
        return edit(command);
    }
  }

  return Object.freeze({ configureAdmittedFolder });
}
