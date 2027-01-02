import type { ProductConfigurationCommand } from "../../../ipc/configuration/contract";

export type GuideChoices = Pick<
  Extract<ProductConfigurationCommand, { kind: "computer.guide-folder" }>,
  | "observe"
  | "continues"
  | "access"
  | "commands"
  | "filePolicy"
  | "gitHistoryApproved"
>;

// Only the ordinary folder check can settle an unknown file edit.
export function checkOnly(choices: GuideChoices): boolean {
  return (
    !choices.observe &&
    choices.continues === undefined &&
    choices.access === undefined &&
    choices.commands === undefined &&
    choices.filePolicy === undefined &&
    choices.gitHistoryApproved === undefined
  );
}

/**
 * A command that only takes access away: a folder, the right to write in one,
 * or the commands. Nothing unconfirmed holds it, only its own send under way:
 * Go withdraws the approval before it writes, and judges the rest.
 */
export function takesAway(command: ProductConfigurationCommand): boolean {
  return (
    (command.kind === "claude" && command.choice.enabled === false) ||
    command.kind === "computer.remove-workspace" ||
    command.kind === "computer.update-commands" ||
    (command.kind === "computer.guide-folder" &&
      !command.continues &&
      (command.access === "read" ||
        command.commands === "none" ||
        command.gitHistoryApproved === false) &&
      command.access !== "write" &&
      (command.commands === undefined || command.commands === "none") &&
      !command.filePolicy &&
      !command.gitHistoryApproved)
  );
}
