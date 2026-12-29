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
    const current = port.snapshot();
    const selection = current.evidence?.value;
    const { workspaces } = picking.configuration.settings.computer;
    if (
      result?.state !== "applied" ||
      current.evidence === before.evidence ||
      !soleIntent(before, current, "computer.add-workspace") ||
      selection?.kind !== "computer.workspace-selection" ||
      current.configuration?.status !== "ready" ||
      current.evidence?.revision !== current.configuration.settings.revision ||
      // Picking a folder that is already approved changes nothing, and checks it.
      !sameScope(
        picking,
        current,
        workspaces.some((item) => item.workspaceId === selection.workspaceId)
          ? undefined
          : { kind: "addition", workspaceId: selection.workspaceId },
      )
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
