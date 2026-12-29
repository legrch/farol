import { guideFolder, sendGuide } from "./update";
import { soleIntent } from "../../command/dispatch/intents";
import type { FolderPort } from "./change";
import { connected, hold, stillOwed } from "./flow";

/** Asks the owner for a folder, adds it to read, and checks its access. */
export async function chooseFolder(port: FolderPort): Promise<void> {
  const { flow } = port;
  if (flow.busy || flow.unconfirmed) return;
  hold(
    flow,
    true,
    stillOwed(flow, port.snapshot()) || connected(port.snapshot())
      ? () => true
      : undefined,
  );
  try {
    const picking = port.snapshot();
    const picked = await port.run({ kind: "computer.choose-workspace" });
    const before = port.snapshot();
    const evidence = before.evidence;
    if (
      picked?.state !== "applied" ||
      before.destination !== picking.destination ||
      evidence === picking.evidence ||
      !soleIntent(picking, before, "computer.choose-workspace") ||
      evidence?.value.kind !== "computer.workspace-pick" ||
      before.configuration?.status !== "ready" ||
      evidence.revision !== before.configuration.settings.revision ||
      before.buildId !== picking.buildId
    )
      return;
    const previousRuntime =
      before.configuration.settings.connectors.secureMcp.runtime
        ?.runtimeGeneration;
    const result = await port.run({
      kind: "computer.add-workspace",
      selectionId: evidence.value.selectionId,
      access: "read",
    });
    const current = port.snapshot();
    const selection = current.evidence?.value;
    if (
      result?.state !== "applied" ||
      current.destination !== picking.destination ||
      current.evidence === before.evidence ||
      !soleIntent(before, current, "computer.add-workspace") ||
      selection?.kind !== "computer.workspace-selection" ||
      current.configuration?.status !== "ready" ||
      current.evidence?.revision !== current.configuration.settings.revision ||
      current.buildId !== before.buildId ||
      !current.configuration.settings.computer.workspaces.some(
        (item) => item.workspaceId === selection.workspaceId,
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
    hold(flow, false);
  }
}
