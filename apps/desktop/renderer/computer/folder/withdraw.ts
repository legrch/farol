import type { ProductConfigurationCommand } from "../../../../../src/pkg/product-settings/contract";

/**
 * A command that only takes access away: a folder, the right to write in one,
 * or the commands. Nothing unconfirmed holds it, only its own send under way:
 * Go withdraws the approval before it writes, and judges the rest.
 */
export function takesAway(command: ProductConfigurationCommand): boolean {
  return (
    command.kind === "computer.remove-workspace" ||
    (command.kind === "computer.update-access" && command.access === "read") ||
    (command.kind === "computer.update-commands" && command.commands === "none")
  );
}
