import { intention, soleIntent } from "../../command/dispatch/intents";
import { type FolderPort, sameScope } from "./change";
import { connected, hold } from "./flow";
import { guideFolder, sendGuide } from "./update";

/** Takes a folder's approval away, then checks the folders that remain. */
export async function removeFolder(
  port: FolderPort,
  workspaceId: string,
): Promise<void> {
  const { flow } = port;
  const before = port.rendered ?? port.snapshot();
  if (before.configuration?.status !== "ready") return;
  const previous = before.configuration.settings.computer;
  const previousRuntime =
    before.configuration.settings.connectors.secureMcp.runtime
      ?.runtimeGeneration;
  const retained = previous.workspaces.filter(
    (item) => item.workspaceId !== workspaceId,
  );
  const follows =
    !flow.busy && !flow.unconfirmed && sameScope(before, port.snapshot());
  if (follows) hold(flow, true, connected(before) ? () => true : undefined);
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
      follows &&
      soleIntent(
        before,
        current,
        "computer.remove-workspace",
        intention("computer.remove-workspace", workspaceId),
      ) &&
      sameScope(before, current, { kind: "removal", workspaceId }) &&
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
    if (follows) hold(flow, false);
  }
}
