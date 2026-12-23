import { describe, expect, it, vi } from "vitest";
import { createConfigurationComputer } from "./computer";
import type { ConfigurationComputerPorts } from "./computer";
import type { ComputerConfigurationCommand } from "./computer";
import { ProductSettingsSchema } from "../../../src/pkg/product-settings/contract";

function settingsWithWorkspace(workspace: unknown) {
  return ProductSettingsSchema.parse({
    schema: 1,
    revision: 1,
    general: {
      openAtLaunch: "browser",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: "00000000-0000-4000-8000-000000000002",
      generation: 1,
      name: "This Mac",
      commands: "verification",
      workspaces: [workspace],
    },
    setup: {
      journey: { currentStep: "verify", dismissed: false },
      chatgpt: {
        visited: true,
        skipped: false,
        configured: true,
        reachable: "reachable",
        verified: null,
        needsAction: null,
        unavailable: null,
        outcomeUnknown: false,
      },
      computer: {
        visited: true,
        skipped: false,
        configured: true,
        reachable: "reachable",
        verified: null,
        needsAction: null,
        unavailable: null,
        outcomeUnknown: false,
      },
      connect: {
        visited: true,
        skipped: false,
        configured: true,
        reachable: "reachable",
        verified: null,
        needsAction: null,
        unavailable: null,
        outcomeUnknown: false,
      },
      hosts: {
        visited: true,
        skipped: false,
        configured: true,
        reachable: "reachable",
        verified: null,
        needsAction: null,
        unavailable: null,
        outcomeUnknown: false,
      },
      verify: {
        visited: true,
        skipped: false,
        configured: true,
        reachable: "reachable",
        verified: null,
        needsAction: null,
        unavailable: null,
        outcomeUnknown: false,
      },
    },
  });
}

function makePorts(
  overrides: Partial<Record<string, unknown>> = {},
): ConfigurationComputerPorts {
  const configuration = {
    snapshot: () => ({
      status: "ready" as const,
      settings: { computer: { workspaces: [] } },
    }),
  };
  const ports = {
    configuration: () => configuration,
    configurationFailure: vi.fn((error: string) => ({ ok: false, error })),
    folders: {
      configureAdmittedFolder: vi.fn(async () => ({ ok: true })),
    },
    verifiedProductWorkspace: vi.fn(() => ({ status: "not_found" })),
    compiledGoCore: () => null,
    verificationWorkspaceAction: vi.fn(() => null),
    workspaceCommandFailure: vi.fn((code: string) => ({
      ok: false,
      error: code,
    })),
    ...overrides,
  };
  return ports as unknown as ConfigurationComputerPorts;
}

describe("configuration computer", () => {
  it("refuses when configuration is unavailable", async () => {
    const ports = makePorts({ configuration: () => null });
    const computer = createConfigurationComputer(ports);
    const result = await computer.configureAdmittedComputer({
      kind: "computer.rename",
      name: "Renamed",
    } as ComputerConfigurationCommand);
    expect(result).toMatchObject({ ok: false, error: "SETTINGS_UNAVAILABLE" });
  });

  const workspaceId = "00000000-0000-4000-8000-000000000001";
  it.each([
    [{ kind: "computer.rename", name: "a" }, "rename", { name: "a" }],
    [
      { kind: "computer.remove-workspace", workspaceId },
      "remove",
      { workspaceId },
    ],
    [
      {
        kind: "computer.update-exclusions",
        workspaceId,
        excludedPaths: ["b/c"],
      },
      "exclude",
      { workspaceId, excludedPaths: ["/tmp/project/b/c"] },
    ],
    [
      { kind: "computer.update-access", workspaceId, access: "write" },
      "access",
      { workspaceId, access: "write" },
    ],
    [
      { kind: "computer.update-git-history", workspaceId, approved: true },
      "history",
      { workspaceId, approved: true },
    ],
    [
      { kind: "computer.update-commands", commands: "none" },
      "commands",
      { commands: "none" },
    ],
    [
      { kind: "computer.update-file-policy", filePolicy: "approved-roots-v1" },
      "policy",
      { filePolicy: "approved-roots-v1" },
    ],
  ])(
    "asks one change of the authority for %o",
    async (command, kind, input) => {
      const settings = settingsWithWorkspace({
        workspaceId,
        root: "/tmp/project",
        label: "project",
        access: "read",
        excludedPaths: [],
        rootIdentity: { device: "1", inode: "2" },
      });
      const answer = { ok: true };
      const change = vi.fn(async () => answer);
      const computer = createConfigurationComputer(
        makePorts({
          configuration: () => ({
            snapshot: () => ({ status: "ready", settings }),
          }),
          authority: { change },
        }),
      );
      await expect(
        computer.configureAdmittedComputer(
          command as ComputerConfigurationCommand,
        ),
      ).resolves.toBe(answer);
      expect(change).toHaveBeenCalledExactlyOnceWith(command, kind, input);
    },
  );

  it("excludes nothing in a folder that is not saved", async () => {
    const change = vi.fn();
    const computer = createConfigurationComputer(
      makePorts({ authority: { change } }),
    );
    await expect(
      computer.configureAdmittedComputer({
        kind: "computer.update-exclusions",
        workspaceId,
        excludedPaths: [],
      } as ComputerConfigurationCommand),
    ).resolves.toMatchObject({ error: "WORKSPACE_NOT_FOUND" });
    expect(change).not.toHaveBeenCalled();
  });

  it.each([
    "computer.choose-workspace",
    "computer.add-workspace",
    "computer.check-folder",
    "computer.verify-workspace",
    "computer.list-workspace",
    "computer.search-workspace",
    "computer.prepare-workspace-edit",
    "computer.apply-workspace-edit",
    "computer.observe-workspace-edit",
    "computer.ack-workspace-edit",
    "computer.cancel-workspace-edit",
  ])("hands %s to the folder commands", async (kind) => {
    const ports = makePorts();
    const command = { kind } as ComputerConfigurationCommand;
    await createConfigurationComputer(ports).configureAdmittedComputer(command);
    expect(
      ports.folders.configureAdmittedFolder,
    ).toHaveBeenCalledExactlyOnceWith(command);
  });

  it("routes run-git-status through the verification action port", async () => {
    const workspace = {
      workspaceId: "00000000-0000-4000-8000-000000000001",
      root: "/tmp/project",
      label: "project",
      access: "read" as const,
      excludedPaths: [],
      rootIdentity: { device: "1", inode: "2" },
    };
    const settings = settingsWithWorkspace(workspace);
    const action = {
      execute: vi.fn(async () => ({
        ok: true as const,
        value: {
          output: {
            kind: "workspace.command" as const,
            command: "git.status" as const,
            exitCode: 0,
            stdout: "out",
            stderr: "",
            outputBytes: 3,
            network: "none",
            coverage: "tracked-files-only",
            layout: "primary",
          } as const,
        },
      })),
    };
    const ports = makePorts({
      configuration: () => ({
        snapshot: () => ({ status: "ready" as const, settings }),
      }),
      verifiedProductWorkspace: () => ({
        status: "verified" as const,
        workspace,
      }),
      compiledGoCore: () => null,
      verificationWorkspaceAction: vi.fn(() => action),
    });
    const computer = createConfigurationComputer(ports);
    const result = await computer.configureAdmittedComputer({
      kind: "computer.run-git-status",
      workspaceId: workspace.workspaceId,
    } as ComputerConfigurationCommand);
    expect(result).toMatchObject({
      ok: true,
      evidence: { command: "git.status" },
    });
    expect(ports.verificationWorkspaceAction).toHaveBeenCalledTimes(1);
    expect(action.execute).toHaveBeenCalledTimes(1);
  });

  it("refuses run-git-status before building legacy verification action when Go is available", async () => {
    const workspace = {
      workspaceId: "00000000-0000-4000-8000-000000000001",
      root: "/tmp/project",
      label: "project",
      access: "read" as const,
      excludedPaths: [],
      rootIdentity: { device: "1", inode: "2" },
    };
    const settings = settingsWithWorkspace(workspace);
    const verificationWorkspaceAction = vi.fn(() => null);
    const ports = makePorts({
      configuration: () => ({
        snapshot: () => ({ status: "ready" as const, settings }),
      }),
      verifiedProductWorkspace: () => ({
        status: "verified" as const,
        workspace,
      }),
      compiledGoCore: () => ({}),
      verificationWorkspaceAction,
    });
    const computer = createConfigurationComputer(ports);
    const result = await computer.configureAdmittedComputer({
      kind: "computer.run-git-status",
      workspaceId: workspace.workspaceId,
    } as ComputerConfigurationCommand);
    expect(result).toMatchObject({
      ok: false,
      error: "WORKSPACE_COMMAND_UNAVAILABLE",
    });
    expect(verificationWorkspaceAction).not.toHaveBeenCalled();
  });
});
