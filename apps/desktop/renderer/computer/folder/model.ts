// What the folders' page decides without drawing.
import type { ProductSettings } from "../../../../../src/pkg/product-settings/contract";

/** Whether ChatGPT may run commands in every approved folder as it stands. */
export function commandsReady(computer: ProductSettings["computer"]): boolean {
  return (
    computer.commands === "workspace" &&
    computer.filePolicy === "approved-roots-v1" &&
    computer.workspaces.every(
      (workspace) => workspace.gitHistoryApproved === true,
    )
  );
}
