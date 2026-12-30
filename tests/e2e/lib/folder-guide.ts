import assert from "node:assert/strict";
import { randomUUID } from "node:crypto";
import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
  ProductSettings,
} from "../../../apps/desktop/ipc/configuration/contract";
import { selectedConnectorApp } from "../../../apps/desktop/ipc/configuration/selected.ts";

type Guide = Extract<
  ProductConfigurationCommand,
  { kind: "computer.guide-folder" }
>;

/** Bind one request to the last settings returned by the public bridge. */
export function folderGuide(
  { computer, connectors }: ProductSettings,
  buildId: string,
  workspaceId: string,
  plan: Pick<
    Guide,
    "access" | "commands" | "filePolicy" | "gitHistoryApproved"
  > = {},
): Guide {
  const connector = connectors.secureMcp;
  const selectedApp = selectedConnectorApp(connector);
  return {
    kind: "computer.guide-folder",
    operationId: randomUUID(),
    workspaceId,
    ...plan,
    ...(plan.commands && {
      previousCommands: computer.commands,
      commandGeneration: computer.commandGeneration ?? 0,
    }),
    buildId,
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

export function confirmedGuide(
  command: Guide,
  reply: ProductConfigurationResult,
) {
  assert.equal(reply.ok, true, reply.ok ? undefined : reply.error);
  assert.equal(reply.guide?.operationId, command.operationId);
  assert.equal(reply.guide?.state, "done");
  assert.equal(reply.snapshot.status, "ready");
  const settings = reply.snapshot.settings;
  const verified = settings.setup.computer.verified;
  assert.equal(verified?.workspaceId, command.workspaceId);
  assert.equal(verified?.buildId, command.buildId);
  assert.equal(verified?.configRevision, settings.computer.generation);
  const workspace = settings.computer.workspaces.find(
    (item) => item.workspaceId === command.workspaceId,
  );
  assert.ok(workspace?.rootIdentity);
  if (command.access) assert.equal(workspace.access, command.access);
  return settings;
}
