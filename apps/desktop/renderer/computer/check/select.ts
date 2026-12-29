// Saves the name of the ChatGPT app.
import type { Actions } from "../../command/dispatch/actions";

export async function selectApp(
  port: Readonly<{ busy: { current: boolean }; run: Actions["run"] }>,
  chosen: Readonly<{
    appName: string;
    nameValid: boolean;
    tunnelId: string | null;
    connectorGeneration: number;
  }>,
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
