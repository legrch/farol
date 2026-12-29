import { onboardingFacts } from "../../../ipc/computer/onboarding";
import { intention, soleIntent } from "../../command/dispatch/intents";
import { beginChange, type FolderPort } from "./change";
import { connected, hold } from "./flow";
import { updateFolder } from "./update";

/** Takes a folder's approval away, then checks the folders that remain. */
export async function removeFolder(
  port: FolderPort,
  workspaceId: string,
): Promise<void> {
  const { flow } = port;
  if (flow.busy) return;
  const before = port.snapshot();
  if (before.configuration?.status !== "ready") return;
  const change = beginChange(port);
  const initialFacts = onboardingFacts(
    before.configuration.settings,
    before.buildId ?? "",
  );
  const previous = before.configuration.settings.computer;
  const expected = {
    ...previous,
    generation: previous.generation + 1,
    workspaces: previous.workspaces.filter(
      (item) => item.workspaceId !== workspaceId,
    ),
  };
  let remaining: string | undefined;
  hold(flow, true, connected(port.snapshot()) ? change.resumes : undefined);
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
      JSON.stringify(current.configuration.settings.computer) ===
        JSON.stringify(expected)
    ) {
      remaining =
        current.configuration.settings.computer.workspaces[0]?.workspaceId;
    }
  } finally {
    hold(flow, false);
  }
  // The existing guarded flow checks every retained folder with its saved
  // access/commands, and keeps original unknown effects fenced.
  if (remaining !== undefined) {
    const current = port.snapshot();
    const facts = onboardingFacts(
      current.configuration?.status === "ready"
        ? current.configuration.settings
        : null,
      current.buildId ?? "",
    );
    await updateFolder(
      port,
      remaining,
      {},
      {
        change,
        connectWhenConfigured:
          initialFacts.runtimeCurrent &&
          facts.connectionIdentity === initialFacts.connectionIdentity,
        previousRuntimeGeneration:
          before.configuration.settings.connectors.secureMcp.runtime
            ?.runtimeGeneration,
      },
    );
  }
}
