import { intention, soleIntent } from "../../command/dispatch/intents";
import type { FolderPort } from "./change";
import { connected, hold } from "./flow";
import { guideFolder, sendGuide } from "./update";

/** Takes a folder's approval away, then checks the folders that remain. */
export async function removeFolder(
  port: FolderPort,
  workspaceId: string,
): Promise<void> {
  const { flow } = port;
  if (flow.busy) return;
  const before = port.snapshot();
  if (before.configuration?.status !== "ready") return;
  const previous = before.configuration.settings.computer;
  const previousRuntime =
    before.configuration.settings.connectors.secureMcp.runtime
      ?.runtimeGeneration;
  const retained = previous.workspaces.filter(
    (item) => item.workspaceId !== workspaceId,
  );
  hold(flow, true, connected(port.snapshot()) ? () => true : undefined);
  try {
    const result = await port.run({
      kind: "computer.remove-workspace",
      workspaceId,
    });
    const current = port.snapshot();
    // Follow only this acknowledged removal. A navigation, unknown outcome
    // or any other scope change cannot schedule additional configuration work.
    if (
      result?.state === "applied" &&
      current.destination === before.destination &&
      current.buildId === before.buildId &&
      soleIntent(
        before,
        current,
        "computer.remove-workspace",
        intention("computer.remove-workspace", workspaceId),
      ) &&
      current.configuration?.status === "ready" &&
      current.configuration.settings.computer.commands === previous.commands &&
      current.configuration.settings.computer.filePolicy ===
        previous.filePolicy &&
      JSON.stringify(current.configuration.settings.computer.workspaces) ===
        JSON.stringify(retained) &&
      current.configuration.settings.computer.computerId ===
        previous.computerId &&
      retained.length + 1 === previous.workspaces.length &&
      retained[0]
    ) {
      const command = guideFolder(current, retained[0].workspaceId);
      if (command)
        await sendGuide(port, {
          ...command,
          continues: "removal",
          ...(previousRuntime && { previousRuntime }),
        });
    }
  } finally {
    hold(flow, false);
  }
}
