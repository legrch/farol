import { onboardingFacts } from "../../../ipc/computer/onboarding";
import { soleIntent } from "../../command/dispatch/intents";
import { beginChange, type FolderPort } from "./change";
import { connected, hold, noteStopped, stillOwed } from "./flow";
import { commandsReady } from "./model";

/** Asks the owner for a folder, adds it to read, and checks its access. */
export async function chooseFolder(port: FolderPort): Promise<void> {
  const { flow } = port;
  if (flow.busy || flow.access.requiresReadback()) return;
  const change = beginChange(port);
  hold(
    flow,
    true,
    stillOwed(flow, port.snapshot()) || connected(port.snapshot())
      ? change.resumes
      : undefined,
  );
  try {
    const picking = port.snapshot();
    const initialFacts = onboardingFacts(
      picking.configuration?.status === "ready"
        ? picking.configuration.settings
        : null,
      picking.buildId ?? "",
    );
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
    const wasRunning = stillOwed(flow, port.snapshot()) || connected(picking);
    await flow.access.run(
      change.access,
      {
        workspaceId: selection.workspaceId,
        includeGitWithCommands: true,
        ...(initialFacts.available &&
        picking.configuration?.status === "ready" &&
        commandsReady(picking.configuration.settings.computer)
          ? { commands: "workspace" as const }
          : {}),
        connectWhenConfigured:
          initialFacts.runtimeCurrent &&
          onboardingFacts(current.configuration.settings, current.buildId ?? "")
            .connectionIdentity === initialFacts.connectionIdentity,
        ...(initialFacts.runtimeCurrent &&
        picking.configuration?.status === "ready" &&
        picking.configuration.settings.connectors.secureMcp.runtime
          ? {
              previousRuntimeGeneration:
                picking.configuration.settings.connectors.secureMcp.runtime
                  .runtimeGeneration,
            }
          : {}),
      },
      onboardingFacts(current.configuration.settings, current.buildId ?? ""),
    );
    // From before the pick: adding the folder may itself have stopped it.
    noteStopped(flow, port.snapshot(), wasRunning && !change.disconnected());
  } finally {
    hold(flow, false);
  }
}
