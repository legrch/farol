import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
} from "../../../ipc/configuration/contract";
import { createFolderLink, type LinkPorts } from "./link";
import { createChoice } from "./choose";
import { createGuide } from "./guide";
import { createEdit } from "./edit";

// Go judges and records folder commands. The desktop opens the native picker and
// shows the answer. Each command is asked once.

export type FolderCommand = Extract<
  ProductConfigurationCommand,
  {
    kind:
      | "computer.choose-workspace"
      | "computer.add-workspace"
      | "computer.guide-folder"
      | "computer.observe-workspace-edit"
      | "computer.ack-workspace-edit";
  }
>;

export type FolderCommandPorts = Readonly<
  LinkPorts &
    Parameters<typeof createChoice>[0] &
    Parameters<typeof createGuide>[0]
>;

export function createFolderCommands(ports: FolderCommandPorts) {
  const link = createFolderLink(ports);
  const { choose, add } = createChoice(ports, link);
  const guide = createGuide(ports);
  const edit = createEdit(link);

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
      case "computer.observe-workspace-edit":
      case "computer.ack-workspace-edit":
        return edit(command);
    }
  }

  return Object.freeze({ configureAdmittedFolder });
}
