import { guideFolder, sendGuide } from "./update";
import { soleIntent } from "../../command/dispatch/intents";
import { type FolderPort, sameScope } from "./change";
import { connected, hold, stillOwed } from "./flow";

/** Asks the owner for a folder, adds it to read, and checks its access. */
export async function chooseFolder(port: FolderPort): Promise<void> {
  const { flow } = port;
  if (flow.busy || flow.unconfirmed) return;
  const picking = port.rendered ?? port.snapshot();
  if (
    picking.configuration?.status !== "ready" ||
    !sameScope(picking, port.snapshot())
  )
    return;
  const previousRuntime =
    picking.configuration.settings.connectors.secureMcp.runtime
      ?.runtimeGeneration;
  flow.picking = true;
  hold(
    flow,
    true,
    stillOwed(flow, picking) || connected(picking) ? () => true : undefined,
  );
  try {
    const picked = await port.run({ kind: "computer.choose-workspace" });
    flow.picking = false;
    flow.changed();
    const before = port.snapshot();
    const evidence = before.evidence;
    if (
      picked?.state !== "applied" ||
      !sameScope(picking, before) ||
      evidence === picking.evidence ||
      !soleIntent(picking, before, "computer.choose-workspace") ||
      evidence?.value.kind !== "computer.workspace-pick" ||
      before.configuration?.status !== "ready" ||
      evidence.revision !== before.configuration.settings.revision
    )
      return;
    const result = await port.run({
      kind: "computer.add-workspace",
      selectionId: evidence.value.selectionId,
      access: "read",
    });
    const selection = result?.addedFolder;
    if (result?.state !== "applied" || !selection) return;
    const shown = port.snapshot().configuration;
    if (
      shown?.status === "ready" &&
      shown.settings.revision < selection.revision
    )
      await port.refresh();
    const current = port.snapshot();
    const { workspaces } = picking.configuration.settings.computer;
    if (
      !soleIntent(before, current, "computer.add-workspace") ||
      current.configuration?.status !== "ready" ||
      selection.revision !== current.configuration.settings.revision ||
      !sameScope(picking, current, {
        kind: workspaces.some(
          (item) => item.workspaceId === selection.workspaceId,
        )
          ? "approved"
          : "addition",
        workspaceId: selection.workspaceId,
      })
    )
      return;
    const command = guideFolder(current, selection.workspaceId);
    if (command)
      await sendGuide(port, {
        ...command,
        continues: "addition",
        ...(previousRuntime && { previousRuntime }),
      });
  } finally {
    flow.picking = false;
    hold(flow, false);
  }
}
