import type { ProductConfigurationCommand } from "../../../ipc/configuration/contract";
import { selectedConnectorApp } from "../../../ipc/configuration/selected";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { FolderPort } from "./change";
import { connected, hold, settleGuide, observeGuides, stillOwed } from "./flow";
import { takesAway } from "./withdraw";

/** What the owner changes of a folder; nothing where it is only checked. */
export type FolderPlan = Readonly<{
  access?: "read" | "write";
  commands?: "none" | "workspace" | "full";
  filePolicy?: "approved-roots-v1";
  gitHistoryApproved?: boolean;
}>;

type Guide = Extract<
  ProductConfigurationCommand,
  { kind: "computer.guide-folder" }
>;

/** The scope the owner saw, including every folder affected by Commands. */
export function guideFolder(
  snapshot: WindowSnapshot,
  workspaceId: string,
  plan: FolderPlan = {},
): Guide | null {
  if (
    snapshot.status !== "current" ||
    snapshot.configuration?.status !== "ready" ||
    !snapshot.buildId
  )
    return null;
  const { computer, connectors } = snapshot.configuration.settings;
  if (!computer.workspaces.some((item) => item.workspaceId === workspaceId))
    return null;
  const connector = connectors.secureMcp;
  const selectedApp = selectedConnectorApp(connector);
  return {
    kind: "computer.guide-folder",
    operationId: crypto.randomUUID(),
    workspaceId,
    ...plan,
    ...(plan.commands && {
      previousCommands: computer.commands,
      commandGeneration: computer.commandGeneration ?? 0,
    }),
    buildId: snapshot.buildId,
    generation: computer.generation,
    folderIds: computer.workspaces.map((item) => item.workspaceId).sort(),
    connectorGeneration: connector.generation,
    credential: connector.credential,
    ...(connector.tunnelId && { tunnelId: connector.tunnelId }),
    ...(connector.tunnelClient && {
      executableSha256: connector.tunnelClient.executableSha256,
    }),
    ...(selectedApp && { selectedApp }),
  };
}

/** One operation, including when a picker or removal already holds this page. */
export async function sendGuide(
  port: FolderPort,
  command: Guide,
): Promise<void> {
  const { flow } = port;
  if (flow.unconfirmed && !takesAway(command)) return;
  const { operationId } = command;
  const order = (flow.submitted ?? 0) + 1;
  flow.submitted = order;
  const dispatch = await port.runClassified(command);
  if (dispatch.state === "not-sent") return;
  const answer = dispatch.result?.guide;
  const matched = answer?.operationId === operationId;
  const grant = command.commands === "full" || command.commands === "workspace";
  // These steps of Full follow its confirmed write: the access is not in doubt.
  const restoring =
    command.commands === "full" &&
    ["verify", "check", "start"].includes(answer?.step ?? "");
  if (
    (!matched && (!dispatch.result || dispatch.result.state === "unknown")) ||
    (matched &&
      grant &&
      !restoring &&
      answer.state === "unknown" &&
      answer.step !== "stop")
  ) {
    flow.unconfirmed = true;
    if (grant) flow.unconfirmedCommands = operationId;
    (flow.awaiting ??= new Map()).set(operationId, order);
    observeGuides(flow, port.snapshot());
  } else if (matched) {
    settleGuide(flow, port.snapshot(), order, answer);
  }
  if (!flow.busy) flow.changed();
}

/** Changes a folder's access as planned and checks it. */
export async function updateFolder(
  port: FolderPort,
  workspaceId: string,
  plan: FolderPlan = {},
): Promise<void> {
  const { flow } = port;
  const snapshot = port.rendered ?? port.snapshot();
  const command = guideFolder(snapshot, workspaceId, plan);
  if (!command) return;
  if (flow.busy || flow.unconfirmed) {
    if (takesAway(command)) await sendGuide(port, command);
    return;
  }
  hold(
    flow,
    true,
    stillOwed(flow, snapshot) || connected(snapshot) ? () => true : undefined,
  );
  try {
    await sendGuide(port, command);
  } finally {
    hold(flow, false);
  }
}
