import type { FolderPort } from "./change";

/** Starts the connection that a folder check left stopped. */
export async function connectAgain(
  port: Pick<FolderPort, "flow" | "run">,
): Promise<void> {
  const { flow } = port;
  flow.connectRefused = null;
  const result = await port.run({ kind: "connector.start" });
  // An unknown start says so itself, and is not called a failure here.
  flow.connectRefused = result?.state === "refused" ? result : null;
  flow.changed();
}
