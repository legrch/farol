import { identityBoundWorkspaces } from "../../apps/desktop/host/workspaces";
import {
  ReadonlyComputerLaunchContractSchema,
  type CodexTaskRouteLaunch,
  type ReadonlyComputerLaunchContract,
} from "../../src/modules/computer/infra/mcp/launch-contract";
import { ownerSettingsComputerApproval } from "../../src/modules/computer/infra/repo/settings";
import type { ProductSettings } from "../../src/pkg/product-settings/contract";

// A launch contract for tests of the code that still reads one. No product code
// writes it, so only the fields those tests need are built here.
export function computerLaunch(
  settings: ProductSettings,
  input: Readonly<{
    now: number;
    runtimeId: string;
    ownerSettingsRoot?: string;
    codexTasks?: CodexTaskRouteLaunch;
  }>,
): ReadonlyComputerLaunchContract {
  const approval = ownerSettingsComputerApproval(settings, input.now);
  const participantId = `secure-mcp-main-${input.runtimeId}`;
  return ReadonlyComputerLaunchContractSchema.parse({
    schema: 2,
    ...(input.ownerSettingsRoot === undefined
      ? {}
      : {
          approvalSource: {
            kind: "owner-settings/v1",
            root: input.ownerSettingsRoot,
            connectorGeneration: settings.connectors.secureMcp.generation,
          },
        }),
    approval,
    admission: {
      authorityId: `secure-mcp-authority-${input.runtimeId}`,
      ownerId: "owner-desktop",
      sessionId: `secure-mcp-session-${input.runtimeId}`,
      taskId: `secure-mcp-task-${input.runtimeId}`,
      taskEpoch: settings.computer.generation,
      computerId: settings.computer.computerId,
      computerGeneration: settings.computer.generation,
      workspaces: identityBoundWorkspaces(settings.computer.workspaces).map(
        ({ workspaceId, root, access }) => ({
          workspaceId,
          mode: "subtree" as const,
          root,
          access,
        }),
      ),
      excludedPaths: approval.excludedPaths,
      capabilities: approval.capabilities,
      network: "none",
      commands: approval.commands,
      expiresAt: approval.expiresAt,
    },
    delegationChain: [
      {
        participantId,
        role: "main",
        mutationOwnership: approval.capabilities.includes("workspace.write")
          ? "task"
          : "none",
      },
    ],
    binding: {
      participantId,
      turnId: `secure-mcp-turn-${input.runtimeId}`,
      generation: settings.computer.generation,
    },
    connectorVerification: { challengeSha256: "a".repeat(64) },
    ...(input.codexTasks === undefined ? {} : { codexTasks: input.codexTasks }),
  });
}
