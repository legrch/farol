import os from "node:os";
import path from "node:path";
import fs from "node:fs";
import { afterEach, describe, expect, it, vi } from "vitest";

import { GoSettingsListWorkspace } from "../../../src/apps/desktop/go-settings-workspace";
import type { ProductSettings } from "../../../src/pkg/product-settings/contract";
import { createShellWorkspace, type ShellWorkspacePorts } from "./workspace";

// The composition only: that each owner is built on first use, reads main's
// state at the call, and reaches the dialogs and the log it was given. The
// commands and folder rules are tested in apps/desktop/configuration.

const roots: string[] = [];
const logs: { shutdown: () => Promise<boolean> }[] = [];
afterEach(async () => {
  // A live writer could recreate its directory after the removal.
  const settled = await Promise.all(
    logs.splice(0).map((log) => log.shutdown()),
  );
  expect(settled).not.toContain(false);
  for (const root of roots.splice(0))
    fs.rmSync(root, { recursive: true, force: true });
});

function fixture() {
  const state = {
    window: null as object | null,
    core: null as object | null,
    compiled: null as unknown,
    env: {} as Record<string, string | undefined>,
    directory: () => "/unused",
  };
  const authority = { withReservation: vi.fn() };
  const admission = { occupied: () => false, closed: () => false };
  const nativeWorkspace = { execute: vi.fn() };
  const dialog = {
    showOpenDialog: vi.fn(async () => ({
      canceled: true,
      filePaths: [] as string[],
    })),
    showMessageBox: vi.fn(async () => ({ response: 0 })),
  };
  const configuration = vi.fn(() => null);
  const ports = {
    configuration,
    configurationFailure: (error: string) => ({ ok: false, error }),
    authorityTransitions: vi.fn(() => authority),
    desktopAdmission: vi.fn(() => admission),
    codexAgentOperationActive: () => false,
    secureMcpConnectorRuntime: () => null,
    workspaceCheckEvidence: () => "",
    desktopGoCore: () => state.core,
    compiledGoCore: () => state.compiled,
    nativeWorkspace,
    window: () => state.window,
    dialog,
    discoverExecutables: vi.fn(),
    env: state.env,
    operationsDirectory: () => state.directory(),
  };
  const shell = createShellWorkspace(ports as unknown as ShellWorkspacePorts);
  return { state, ports, dialog, nativeWorkspace, shell };
}

const workspace = {
  workspaceId: "w",
  root: "/approved",
} as never;
const labels = { title: "Attach", buttonLabel: "Use" };

describe("shell workspace owners", () => {
  it("reads nothing main declares later until the first call", () => {
    const { ports } = fixture();
    expect(ports.authorityTransitions).not.toHaveBeenCalled();
    expect(ports.desktopAdmission).not.toHaveBeenCalled();
    expect(ports.configuration).not.toHaveBeenCalled();
  });

  it("builds the folder host once", async () => {
    const { shell, ports } = fixture();
    await shell.measuredRootIdentity("/missing-farol-root");
    await shell.measuredRootIdentity("/missing-farol-root");
    expect(ports.authorityTransitions).toHaveBeenCalledOnce();
    expect(ports.desktopAdmission).toHaveBeenCalledOnce();
  });

  it("reads the window at the call, not at construction", async () => {
    const { shell, state, dialog } = fixture();
    expect(await shell.selectedWorkspace()).toBe("invalid");
    expect(await shell.selectedWorkspaceFile(workspace, labels)).toBe(
      "invalid",
    );
    expect(dialog.showOpenDialog).not.toHaveBeenCalled();
    const owner = {};
    state.window = owner;
    expect(await shell.selectedWorkspace()).toBe("cancelled");
    expect(dialog.showOpenDialog).toHaveBeenLastCalledWith(
      owner,
      expect.objectContaining({ title: "Choose a workspace" }),
    );
    expect(await shell.selectedWorkspaceFile(workspace, labels)).toBe(
      "cancelled",
    );
    expect(dialog.showOpenDialog).toHaveBeenLastCalledWith(
      owner,
      expect.objectContaining({ title: "Attach", defaultPath: "/approved" }),
    );
  });

  it("sees an environment seam set after construction", async () => {
    const { shell, state, dialog } = fixture();
    state.env.FAROL_E2E = "1";
    state.env.FAROL_E2E_CANCEL_WORKSPACE_PICKER = "1";
    state.env.FAROL_E2E_WORKSPACE_FILE = "/approved/notes.md";
    expect(await shell.selectedWorkspace()).toBe("cancelled");
    expect(await shell.selectedWorkspaceFile(workspace, labels)).toBe(
      "notes.md",
    );
    expect(dialog.showOpenDialog).not.toHaveBeenCalled();
  });

  it("reads the compiled declaration and the Go core at the call", async () => {
    const { shell, state, nativeWorkspace } = fixture();
    const settings = { computer: { generation: 1 } } as ProductSettings;
    expect(shell.codexAgentCheckWorkspace(settings)).toBe(nativeWorkspace);
    state.compiled = {};
    expect(shell.codexAgentCheckWorkspace(settings)).toBeInstanceOf(
      GoSettingsListWorkspace,
    );
    expect(await shell.inspectOwnerWorkspace(1, workspace, null, "x")).toEqual({
      ok: false,
      code: "WORKSPACE_READ_FAILED",
    });
    const inspect = vi.fn(async () => ({ root: { path: "/elsewhere" } }));
    state.core = { inspectSettingsWorkspace: inspect };
    expect(await shell.inspectOwnerWorkspace(1, workspace, null, "x")).toEqual({
      ok: false,
      code: "WORKSPACE_ROOT_CHANGED",
    });
    expect(inspect).toHaveBeenCalledOnce();
  });

  it("maps failures through the configuration failure it was given", async () => {
    const { shell } = fixture();
    expect(shell.workspaceReadFailure("WORKSPACE_NOT_TEXT")).toEqual({
      ok: false,
      error: "WORKSPACE_NOT_TEXT",
    });
    expect(shell.workspaceCommandFailure("AUTHORITY_PATH_DENIED")).toEqual({
      ok: false,
      error: "WORKSPACE_COMMAND_APPROVAL_REQUIRED",
    });
    expect(
      shell.workspaceMutationFailure("WORKSPACE_MUTATION_OUTCOME_UNKNOWN"),
    ).toEqual({ ok: false, error: "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" });
    expect(shell.goWorkspaceEditResult({} as never, false)).toEqual({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
    });
    expect(shell.verifiedProductWorkspace("w")).toEqual({
      status: "not_found",
    });
    await expect(shell.withdrawDriftedWorkspaceChecksAtLaunch()).resolves.toBe(
      true,
    );
  });
});

describe("operations log", () => {
  it("opens one log on first use and never for a peek", () => {
    const { shell, state } = fixture();
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), "farol-ops-"));
    roots.push(directory);
    const asked = vi.fn(() => directory);
    state.directory = asked;
    expect(shell.openedOperationsStore()).toBeUndefined();
    expect(asked).not.toHaveBeenCalled();
    const log = shell.operationsStore();
    logs.push(log);
    expect(log.directory).toBe(directory);
    expect(shell.operationsStore()).toBe(log);
    expect(shell.openedOperationsStore()).toBe(log);
    expect(asked).toHaveBeenCalledOnce();
  });

  it("surfaces a failed open and caches nothing", () => {
    const { shell, state } = fixture();
    state.directory = () => {
      throw new Error("PROFILE_PATH_UNAVAILABLE");
    };
    expect(() => shell.operationsStore()).toThrow("PROFILE_PATH_UNAVAILABLE");
    expect(shell.openedOperationsStore()).toBeUndefined();
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), "farol-ops-"));
    roots.push(directory);
    state.directory = () => directory;
    const log = shell.operationsStore();
    logs.push(log);
    expect(log.directory).toBe(directory);
  });
});
