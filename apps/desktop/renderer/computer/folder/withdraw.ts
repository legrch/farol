import type { ProductConfigurationCommand } from "../../../ipc/configuration/contract";

/**
 * A command that only takes access away: a folder, the right to write in one,
 * or the commands. Nothing unconfirmed holds it, only its own send under way:
 * Go withdraws the approval before it writes, and judges the rest.
 */
export function takesAway(command: ProductConfigurationCommand): boolean {
  return (
    command.kind === "computer.remove-workspace" ||
    (command.kind === "computer.guide-folder" &&
      (command.access === "read" || command.commands === "none") &&
      command.access !== "write" &&
      (command.commands === undefined || command.commands === "none") &&
      !command.filePolicy &&
      !command.gitHistoryApproved)
  );
}
