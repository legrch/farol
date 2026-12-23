import fs from "node:fs";
import { describe, expect, it, vi } from "vitest";

import { createConfigurationComputer } from "../../apps/desktop/configuration/computer";
import type { ConfigurationComputerPorts } from "../../apps/desktop/configuration/computer";
import { ProductSettingsSchema } from "../../src/pkg/product-settings/contract";
import { SYNTHETIC_ROOT_IDENTITY } from "../fixtures/root-identity";

const runtimeStatus = fs.readFileSync("apps/desktop/runtime/status.ts", "utf8");

const workspaceId = "00000000-0000-4000-8000-000000000001";
const referenceId = "00000000-0000-4000-8000-000000000002";

function readiness() {
  return {
    visited: false,
    skipped: false,
    configured: false,
    reachable: "unknown" as const,
    verified: null,
    needsAction: "Complete this step.",
    unavailable: null,
    outcomeUnknown: false,
  };
}

const settings = ProductSettingsSchema.parse({
  schema: 1,
  revision: 1,
  general: {
    openAtLaunch: "browser",
    sidebarDefault: "full",
    activityDetail: "summary",
  },
  computer: {
    computerId: "00000000-0000-4000-8000-000000000010",
    generation: 7,
    name: "This Mac",
    workspaces: [
      {
        workspaceId,
        root: "/workspace/primary",
        label: "Primary",
        access: "read",
        excludedPaths: ["/workspace/primary/private"],
        rootIdentity: SYNTHETIC_ROOT_IDENTITY,
      },
      {
        workspaceId: referenceId,
        root: "/workspace/reference",
        label: "Reference",
        access: "read",
        excludedPaths: [],
        rootIdentity: SYNTHETIC_ROOT_IDENTITY,
      },
    ],
  },
  nativeHosts: { generation: 1, codex: null },
  setup: {
    journey: { currentStep: "verify", dismissed: false },
    chatgpt: readiness(),
    computer: readiness(),
    connect: readiness(),
    hosts: readiness(),
    verify: readiness(),
  },
});

// Ensure setup.computer.verified names the primary workspace for Git tests.
(
  settings as { setup: { computer: { verified: unknown } } }
).setup.computer.verified = {
  profile: "computer.local.read/1",
  configRevision: 7,
  workspaceId,
  runtimeGeneration: "runtime:build",
  buildId: "0".repeat(64),
  protocol: "readonly-workspace/1",
  verifiedAt: "2026-01-01T00:00:00.000Z",
};

describe("Git status and Git HEAD in a Go-aware build", () => {
  const primaryWorkspace = {
    workspaceId,
    root: "/workspace/primary",
    label: "Primary",
    access: "read" as const,
    excludedPaths: ["/workspace/primary/private"],
    rootIdentity: SYNTHETIC_ROOT_IDENTITY,
  };

  function gitSettings(commands: "none" | "verification" = "verification") {
    return ProductSettingsSchema.parse({
      ...settings,
      computer: { ...settings.computer, commands },
    });
  }

  function gitPorts(overrides: {
    compiledGoCore: unknown;
    commands?: "none" | "verification";
    verified?: boolean;
    verificationAction?: unknown;
  }) {
    const s = gitSettings(overrides.commands ?? "verification");
    const verifiedWorkspace =
      overrides.verified === false
        ? { status: "not_verified" as const }
        : { status: "verified" as const, workspace: primaryWorkspace };
    // This fake owner implements only the branch collaborators exercised below.
    const ports = {
      configuration: () => ({
        snapshot: () => ({ status: "ready" as const, settings: s }),
      }),
      codexAgentOperationActive: () => false,
      configurationFailure: vi.fn((error: string) => ({ ok: false, error })),
      getPendingWorkspacePick: () => null,
      setPendingWorkspacePick: vi.fn(),
      selectedWorkspace: vi.fn(async () => "cancelled" as const),
      measuredRootIdentity: vi.fn(async () => null),
      inspectOwnerWorkspace: vi.fn(async () => ({ ok: true })),
      buildIdentity: () => ({ buildId: "build" }),
      workspaceReadFailure: vi.fn((code: string) => ({
        ok: false,
        error: code,
      })),
      desktopAdmission: {
        occupied: () => false,
        reserveAdmitted: () => ({ release: vi.fn() }),
      },
      secureMcpConnectorRuntime: () => null,
      runtime: () => ({ identity: "runtime" }),
      verifiedProductWorkspace: vi.fn(() => verifiedWorkspace),
      listOwnerWorkspace: vi.fn(async () => ({
        ok: false as const,
        code: "WORKSPACE_READ_FAILED",
      })),
      desktopGoCore: () => null,
      compiledGoCore: () => overrides.compiledGoCore,
      discoverWorkspaceGitMetadata: vi.fn(async () => null),
      verificationWorkspaceAction: vi.fn(
        () => overrides.verificationAction ?? null,
      ),
      getPendingWorkspaceEdit: () => null,
      setPendingWorkspaceEdit: vi.fn(),
      selectedWorkspaceFile: vi.fn(async () => "cancelled" as const),
      goWorkspaceEditResult: vi.fn(() => ({ ok: true })),
      statePaths: () => ({ workspaceMutations: "/tmp/mutations" }),
      workspaceMutationFailure: vi.fn((code: string) => ({
        ok: false,
        error: code,
      })),
      workspaceCommandFailure: vi.fn((code: string) => ({
        ok: false,
        error: code,
      })),
    } as unknown as ConfigurationComputerPorts;
    return ports;
  }

  it.each(["computer.run-git-status", "computer.run-git-head"] as const)(
    "%s refuses a non-command verifier output",
    async (kind) => {
      const execute = vi.fn(async () => ({
        ok: true,
        value: {
          output: { kind: "workspace.entries", entries: [], truncated: false },
        },
      }));
      const ports = gitPorts({
        compiledGoCore: null,
        verificationAction: { execute },
      });
      const computer = createConfigurationComputer(ports);
      await expect(
        computer.configureAdmittedComputer({ kind, workspaceId }),
      ).resolves.toMatchObject({
        ok: false,
        error: "WORKSPACE_COMMAND_FAILED",
      });
      expect(execute).toHaveBeenCalledTimes(1);
    },
  );

  for (const kind of [
    "computer.run-git-status",
    "computer.run-git-head",
  ] as const) {
    it(`${kind} refuses with the closed unavailable code and reaches neither Python nor git`, async () => {
      const ports = gitPorts({ compiledGoCore: { go: true } });
      const computer = createConfigurationComputer(ports);
      const result = await computer.configureAdmittedComputer({
        kind,
        workspaceId,
      });
      expect(result).toMatchObject({
        ok: false,
        error: "WORKSPACE_COMMAND_UNAVAILABLE",
      });
      expect(ports.verificationWorkspaceAction).not.toHaveBeenCalled();
    });
  }

  it("keeps the earlier owner-facing refusals in front of the unavailable one", async () => {
    const off = gitPorts({ compiledGoCore: {}, commands: "none" });
    const offComputer = createConfigurationComputer(off);
    await expect(
      offComputer.configureAdmittedComputer({
        kind: "computer.run-git-status",
        workspaceId,
      }),
    ).resolves.toMatchObject({
      error: "WORKSPACE_COMMAND_APPROVAL_REQUIRED",
    });

    const unverified = gitPorts({ compiledGoCore: {}, verified: false });
    const unverifiedComputer = createConfigurationComputer(unverified);
    await expect(
      unverifiedComputer.configureAdmittedComputer({
        kind: "computer.run-git-head",
        workspaceId,
      }),
    ).resolves.toMatchObject({ error: "WORKSPACE_VERIFICATION_REQUIRED" });

    for (const ports of [off, unverified]) {
      expect(ports.verificationWorkspaceAction).not.toHaveBeenCalled();
    }
  });

  for (const [kind, command] of [
    ["computer.run-git-status", "git.status"],
    ["computer.run-git-head", "git.head"],
  ] as const) {
    it(`a legacy build still runs ${kind} through the native verifier unchanged`, async () => {
      const execute = vi.fn(async (_request: unknown) => ({
        ok: true,
        value: {
          output: {
            kind: "workspace.command",
            command,
            exitCode: 0,
            stdout: "out",
            stderr: "",
            outputBytes: 3,
            network: "none",
            coverage: "tracked-files-only",
            layout: "primary",
          },
        },
      }));
      const ports = gitPorts({
        compiledGoCore: null,
        verificationAction: { execute },
      });
      const computer = createConfigurationComputer(ports);
      const result = await computer.configureAdmittedComputer({
        kind,
        workspaceId,
      });
      expect(ports.verificationWorkspaceAction).toHaveBeenCalledTimes(1);
      expect(execute).toHaveBeenCalledTimes(1);
      expect(execute.mock.calls[0]![0]).toMatchObject({
        workspaceId,
        operation: { kind: "verification.run", command, relativePath: "." },
      });
      expect(result).toMatchObject({
        ok: true,
        evidence: { command },
      });
    });
  }
});

describe("main process and renderer wiring", () => {
  it("publishes whether the Git checks exist", () => {
    expect(runtimeStatus.replace(/\s+/gu, " ")).toContain(
      "gitVerificationAvailable: compiledGoCore === null",
    );
    // The status step still lends the compiled declaration it reads that from.
    expect(
      fs
        .readFileSync("apps/desktop/boot/status.ts", "utf8")
        .replace(/\s+/gu, " "),
    ).toContain(
      "compiledGoCore: base.declarations.compiledGoCore, WORKSPACE_EDIT_ACK_HOLD_ENV,",
    );
  });
});
