import type { ReadonlyComputerCallResponse } from "../../../src/modules/computer/contract/readonly-computer-contract";
import { randomUUID } from "node:crypto";
import path from "node:path";

import type { ProductConfigurationService } from "./product";

import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
  type ProductSettings,
  type ApprovedProductWorkspace,
} from "../../../src/pkg/product-settings/contract";
import type { VerifiedProductWorkspaceResult } from "../../../src/apps/desktop/workspace-descriptor";
import type { createFolderCommands } from "./folder";

export type ComputerConfigurationCommand = Extract<
  ProductConfigurationCommand,
  { kind: `computer.${string}` }
>;

type PublishedVerificationOutput = Extract<
  ReadonlyComputerCallResponse,
  { ok: true }
>["value"]["output"];
type VerificationOutput =
  | Omit<
      Extract<PublishedVerificationOutput, { kind: "workspace.command" }>,
      "relativePath"
    >
  | Readonly<{
      kind: Exclude<PublishedVerificationOutput["kind"], "workspace.command">;
    }>;

export type VerificationWorkspaceAction = Readonly<{
  execute(
    request: Readonly<{
      ownerId: string;
      sessionId: string;
      taskId: string;
      taskEpoch: number;
      participantId: string;
      turnId: string;
      generation: number;
      callId: string;
      workspaceId: string;
      operation: Readonly<{
        kind: "verification.run";
        command: "git.status" | "git.head";
        relativePath: ".";
      }>;
    }>,
  ): Promise<
    | Readonly<{
        ok: true;
        value: Readonly<{
          output: VerificationOutput;
        }>;
      }>
    | Readonly<{ ok: false; error: Readonly<{ code: string }> }>
  >;
}>;

export type ConfigurationComputerPorts = Readonly<{
  configuration: () => ProductConfigurationService | null;
  configurationFailure: (
    error: Extract<ProductConfigurationResult, { ok: false }>["error"],
    connectorAttempt?: Extract<
      ProductConfigurationResult,
      { ok: false }
    >["connectorAttempt"],
  ) => ProductConfigurationResult;
  folders: Pick<
    ReturnType<typeof createFolderCommands>,
    "configureAdmittedFolder"
  >;
  verifiedProductWorkspace: (
    workspaceId: string,
  ) => VerifiedProductWorkspaceResult;
  compiledGoCore: () => unknown;
  verificationWorkspaceAction: (
    settings: ProductSettings,
    workspace: ApprovedProductWorkspace,
    expiresAt: number,
  ) => VerificationWorkspaceAction | null;
  workspaceCommandFailure: (code: string) => ProductConfigurationResult;
}>;

export function createConfigurationComputer(
  ports: ConfigurationComputerPorts,
): Readonly<{
  configureAdmittedComputer: (
    command: ComputerConfigurationCommand,
  ) => Promise<ProductConfigurationResult>;
}> {
  const {
    configuration,
    configurationFailure,
    folders,
    verifiedProductWorkspace,
    compiledGoCore,
    verificationWorkspaceAction,
    workspaceCommandFailure,
  } = ports;

  async function configureAdmittedComputer(
    command: ComputerConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    if (!configuration()) return configurationFailure("SETTINGS_UNAVAILABLE");
    switch (command.kind) {
      case "computer.rename":
        return ProductConfigurationResultSchema.parse(
          await configuration()!.renameComputer(command.name),
        );
      case "computer.remove-workspace":
        return ProductConfigurationResultSchema.parse(
          await configuration()!.removeWorkspace(command.workspaceId),
        );
      case "computer.update-exclusions": {
        const snapshot = configuration()!.snapshot();
        const workspace =
          snapshot.status === "ready"
            ? snapshot.settings.computer.workspaces.find(
                (candidate) => candidate.workspaceId === command.workspaceId,
              )
            : undefined;
        if (!workspace) return configurationFailure("WORKSPACE_NOT_FOUND");
        return ProductConfigurationResultSchema.parse(
          await configuration()!.updateWorkspaceExclusions(
            workspace.workspaceId,
            command.excludedPaths.map((relative) =>
              path.join(workspace.root, ...relative.split("/")),
            ),
          ),
        );
      }
      case "computer.update-access":
        return ProductConfigurationResultSchema.parse(
          await configuration()!.updateWorkspaceAccess(
            command.workspaceId,
            command.access,
          ),
        );
      case "computer.update-git-history":
        return ProductConfigurationResultSchema.parse(
          await configuration()!.updateWorkspaceGitHistory(
            command.workspaceId,
            command.approved,
          ),
        );
      case "computer.update-commands":
        return ProductConfigurationResultSchema.parse(
          await configuration()!.updateComputerCommands(command.commands),
        );
      case "computer.update-file-policy":
        return ProductConfigurationResultSchema.parse(
          await configuration()!.updateComputerFilePolicy(command.filePolicy),
        );
      case "computer.choose-workspace":
      case "computer.add-workspace":
      case "computer.check-folder":
      case "computer.verify-workspace":
      case "computer.list-workspace":
      case "computer.search-workspace":
      case "computer.prepare-workspace-edit":
      case "computer.apply-workspace-edit":
      case "computer.observe-workspace-edit":
      case "computer.ack-workspace-edit":
      case "computer.cancel-workspace-edit":
        return folders.configureAdmittedFolder(command);
      case "computer.run-git-status":
      case "computer.run-git-head": {
        const verificationCommand =
          command.kind === "computer.run-git-status"
            ? "git.status"
            : "git.head";
        const snapshot = configuration()!.snapshot();
        if (snapshot.status !== "ready") {
          return configurationFailure("SETTINGS_UNAVAILABLE");
        }
        if (snapshot.settings.computer.commands === "none") {
          return configurationFailure("WORKSPACE_COMMAND_APPROVAL_REQUIRED");
        }
        const selected = verifiedProductWorkspace(command.workspaceId);
        if (selected.status === "not_found") {
          return configurationFailure("WORKSPACE_NOT_FOUND");
        }
        if (selected.status === "not_verified") {
          return configurationFailure("WORKSPACE_VERIFICATION_REQUIRED");
        }
        // Owner decision 2026-10-20: the fixed Git verifiers run the Python
        // safe-open snapshot and the Command Line Tools Git, and only the
        // explicit legacy build keeps them. A Go build refuses with the closed
        // product code before any authority or helper is built, never retries,
        // and never reaches Python or git.
        if (compiledGoCore() !== null) {
          return configurationFailure("WORKSPACE_COMMAND_UNAVAILABLE");
        }
        const action = verificationWorkspaceAction(
          snapshot.settings,
          selected.workspace,
          Date.now() + 30_000,
        );
        if (!action) {
          return configurationFailure("WORKSPACE_COMMAND_APPROVAL_REQUIRED");
        }
        const result = await action.execute({
          ownerId: "owner-desktop",
          sessionId: "desktop-command-session",
          taskId: "desktop-command-task",
          taskEpoch: snapshot.settings.computer.generation,
          participantId: "desktop-command-main",
          turnId: `desktop-command-${snapshot.settings.computer.generation}`,
          generation: snapshot.settings.computer.generation,
          callId: randomUUID(),
          workspaceId: selected.workspace.workspaceId,
          operation: {
            kind: "verification.run",
            command: verificationCommand,
            relativePath: ".",
          },
        });
        if (!result.ok) return workspaceCommandFailure(result.error.code);
        if (result.value.output.kind !== "workspace.command") {
          return configurationFailure("WORKSPACE_COMMAND_FAILED");
        }
        return ProductConfigurationResultSchema.parse({
          ok: true,
          snapshot: configuration()!.snapshot(),
          evidence: {
            kind: "computer.workspace-command",
            workspaceId: selected.workspace.workspaceId,
            command: result.value.output.command,
            exitCode: result.value.output.exitCode,
            stdout: result.value.output.stdout,
            stderr: result.value.output.stderr,
            outputBytes: result.value.output.outputBytes,
            network: result.value.output.network,
            coverage: result.value.output.coverage,
            layout: result.value.output.layout,
          },
        });
      }
    }
    return configurationFailure("SETTINGS_INPUT_INVALID");
  }

  return Object.freeze({ configureAdmittedComputer });
}
