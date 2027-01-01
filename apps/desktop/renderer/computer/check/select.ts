// Saves the name of the ChatGPT app.
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Actions } from "../../command/dispatch/actions";

type Chosen = Readonly<{
  appName: string;
  nameValid: boolean;
  tunnelId: string | null;
  connectorGeneration: number;
}>;

export async function selectApp(
  port: Readonly<{ busy: { current: boolean }; run: Actions["run"] }>,
  chosen: Chosen,
): Promise<void> {
  const { appName, nameValid, tunnelId, connectorGeneration } = chosen;
  if (!nameValid || port.busy.current || !tunnelId) return;
  await port.run({
    kind: "connector.select-chatgpt-app",
    name: appName,
    tunnelId,
    connectorGeneration,
  });
}

/**
 * Saves the shown name before a test where it is not the saved one: a prefilled
 * name is not a choice. False where the test must not be sent.
 */
export async function keepChoice(
  port: Readonly<{
    busy: { current: boolean };
    saving(value: boolean): void;
    snapshot(): WindowSnapshot;
    run: Actions["run"];
  }>,
  { appName, nameValid }: Pick<Chosen, "appName" | "nameValid">,
): Promise<boolean> {
  if (port.busy.current || !nameValid) return false;
  const before = port.snapshot();
  if (
    before.configuration?.status !== "ready" ||
    !before.configuration.assessment
  )
    return false;
  const saved = before.configuration.settings.connectors.secureMcp;
  const { tunnelId, generation } = saved;
  if (!tunnelId) return false;
  if (before.configuration.assessment.selectedApp === appName) return true;
  port.busy.current = true;
  port.saving(true);
  try {
    const result = await port.run({
      kind: "connector.select-chatgpt-app",
      name: appName,
      tunnelId,
      connectorGeneration: generation,
    });
    if (result?.state !== "applied") return false;
    // The name was saved for the connection it was typed over, and for no other.
    const latest = port.snapshot();
    return (
      latest.destination === before.destination &&
      latest.configuration?.status === "ready" &&
      latest.configuration.assessment?.selectedApp === appName &&
      latest.configuration.settings.connectors.secureMcp.tunnelId ===
        tunnelId &&
      latest.configuration.settings.connectors.secureMcp.generation ===
        generation
    );
  } finally {
    port.busy.current = false;
    port.saving(false);
  }
}
