import {
  mkdir,
  mkdtemp,
  realpath,
  rm,
  symlink,
  writeFile,
} from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  ProductConfigurationResultSchema,
  ProductSettingsSchema,
  type ApprovedProductWorkspace,
  type ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import { GoSettingsListWorkspace } from "./directory";
import { createWorkspaceCommands, type WorkspaceCommandPorts } from "./files";

// The owner-workspace commands over real temporary directories and a fixture
// standing in for main-process state. Every owner is read through a getter the
// test can change after the factory is built, so a test proves a value is taken
// at the call, not at construction. The Go core and the dialog are fakes; the
// folders the picked file is measured against are real.

const workspaceId = "00000000-0000-4000-8000-000000000001";
const roots: string[] = [];

async function scratch(): Promise<string> {
  // Resolved: the system temp path may itself be reached through a link.
  const made = await realpath(await mkdtemp(path.join(os.tmpdir(), "files-")));
  roots.push(made);
  return made;
}

afterEach(async () => {
  await Promise.all(
    roots.splice(0).map((root) => rm(root, { recursive: true, force: true })),
  );
  vi.restoreAllMocks();
});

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

function settingsOf(options: {
  root: string;
  generation: number;
  verifiedRevision: number | null;
  identity: boolean;
}): ProductSettings {
  const parsed = ProductSettingsSchema.parse({
    schema: 1,
    revision: 1,
    general: {
      openAtLaunch: "browser",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: "00000000-0000-4000-8000-000000000010",
      generation: options.generation,
      name: "This Mac",
      workspaces: [
        {
          workspaceId,
          root: options.root,
          label: "Primary",
          access: "read",
          excludedPaths: [],
          ...(options.identity
            ? { rootIdentity: { device: "1", inode: "2" } }
            : {}),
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
  if (options.verifiedRevision !== null)
    (
      parsed as { setup: { computer: { verified: unknown } } }
    ).setup.computer.verified = {
      profile: "computer.local.read/1",
      configRevision: options.verifiedRevision,
      workspaceId,
      runtimeGeneration: "runtime:build",
      buildId: "0".repeat(64),
      protocol: "readonly-workspace/1",
      verifiedAt: "2026-01-01T00:00:00.000Z",
    };
  return parsed;
}

type Failure = { ok: false; error: string };

type Fixture = {
  settings: ProductSettings | null;
  core: {
    listSettingsWorkspace: ReturnType<typeof vi.fn>;
  } | null;
  compiledGoCore: unknown;
  window: object | null;
  dialog: { canceled: boolean; filePaths: string[] };
  env: Record<string, string | undefined>;
};

function build(initial: Partial<Fixture> = {}) {
  const state: Fixture = {
    settings: null,
    core: null,
    compiledGoCore: null,
    window: {},
    dialog: { canceled: false, filePaths: [] },
    env: {},
    ...initial,
  };
  const nativeWorkspace = { execute: vi.fn() };
  const failure = vi.fn((error: string): Failure => ({ ok: false, error }));
  const showOpenDialog = vi.fn(async () => state.dialog);
  const ports = {
    configuration: () =>
      state.settings === null
        ? null
        : {
            snapshot: () => ({
              status: "ready" as const,
              settings: state.settings!,
            }),
          },
    configurationFailure: failure,
    desktopGoCore: () => state.core,
    compiledGoCore: () => state.compiledGoCore,
    nativeWorkspace,
    window: () => state.window,
    showOpenDialog,
    env: state.env,
  } as unknown as WorkspaceCommandPorts;
  return {
    state,
    nativeWorkspace,
    failure,
    showOpenDialog,
    commands: createWorkspaceCommands(ports),
  };
}

function approved(root: string): ApprovedProductWorkspace {
  return settingsOf({
    root,
    generation: 1,
    verifiedRevision: null,
    identity: false,
  }).computer.workspaces[0]!;
}

const labels = { title: "Choose a file", buttonLabel: "Choose" } as const;

describe("failure mappers", () => {
  const read = [
    "WORKSPACE_PATH_REFUSED",
    "WORKSPACE_ROOT_CHANGED",
    "WORKSPACE_NOT_FOUND",
    "WORKSPACE_NOT_A_FILE",
    "WORKSPACE_FILE_TOO_LARGE",
    "WORKSPACE_NOT_TEXT",
    "WORKSPACE_SEARCH_TIMEOUT",
  ];
  it.each(read)("a read keeps %s", (code) => {
    const { commands } = build();
    expect(commands.workspaceReadFailure(code)).toEqual({
      ok: false,
      error: code,
    });
  });
  it.each(["", "WORKSPACE_MUTATION_CONFLICT", "anything"])(
    "a read folds %j into WORKSPACE_READ_FAILED",
    (code) => {
      const { commands } = build();
      expect(commands.workspaceReadFailure(code)).toEqual({
        ok: false,
        error: "WORKSPACE_READ_FAILED",
      });
    },
  );

  const command: [string, string][] = [
    ["AUTHORITY_CAPABILITY_DENIED", "WORKSPACE_COMMAND_APPROVAL_REQUIRED"],
    ["AUTHORITY_COMMAND_DENIED", "WORKSPACE_COMMAND_APPROVAL_REQUIRED"],
    ["AUTHORITY_PATH_DENIED", "WORKSPACE_COMMAND_APPROVAL_REQUIRED"],
    ["WORKSPACE_COMMAND_UNSUPPORTED", "WORKSPACE_COMMAND_UNAVAILABLE"],
    ["WORKSPACE_COMMAND_SANDBOX_UNAVAILABLE", "WORKSPACE_COMMAND_UNAVAILABLE"],
    ["WORKSPACE_COMMAND_EXECUTABLE_UNTRUSTED", "WORKSPACE_COMMAND_UNAVAILABLE"],
    ["WORKSPACE_COMMAND_CANCELLED", "WORKSPACE_COMMAND_CANCELLED"],
    ["WORKSPACE_COMMAND_TIMEOUT", "WORKSPACE_COMMAND_TIMEOUT"],
    [
      "WORKSPACE_COMMAND_OUTPUT_TOO_LARGE",
      "WORKSPACE_COMMAND_OUTPUT_TOO_LARGE",
    ],
    ["WORKSPACE_NOT_GIT_REPOSITORY", "WORKSPACE_NOT_GIT_REPOSITORY"],
    ["WORKSPACE_GIT_HEAD_UNBORN", "WORKSPACE_GIT_HEAD_UNBORN"],
    ["WORKSPACE_ROOT_CHANGED", "WORKSPACE_ROOT_CHANGED"],
    [
      "WORKSPACE_GIT_METADATA_NOT_APPROVED",
      "WORKSPACE_GIT_METADATA_NOT_APPROVED",
    ],
    ...[
      "WORKSPACE_GIT_ALTERNATES_UNSUPPORTED",
      "WORKSPACE_INDEX_CHANGED_DURING_SNAPSHOT",
      "WORKSPACE_CHANGED_DURING_SNAPSHOT",
      "WORKSPACE_TRACKED_LIST_TOO_LARGE",
      "WORKSPACE_TRACKED_PATH_UNSUPPORTED",
      "WORKSPACE_SNAPSHOT_TOO_LARGE",
      "WORKSPACE_SNAPSHOT_CROSS_VOLUME",
      "WORKSPACE_SNAPSHOT_CLONE_UNSUPPORTED",
      "WORKSPACE_PATH_REFUSED",
      "WORKSPACE_NOT_FOUND",
    ].map((code): [string, string] => [code, code]),
    ["", "WORKSPACE_COMMAND_FAILED"],
    ["SOMETHING_ELSE", "WORKSPACE_COMMAND_FAILED"],
  ];
  it.each(command)("a command maps %j to %s", (code, expected) => {
    const { commands } = build();
    expect(commands.workspaceCommandFailure(code)).toEqual({
      ok: false,
      error: expected,
    });
  });

  // The stub above only records the code. In main, configurationFailure parses
  // it through the real result schema, which throws on a code outside its
  // closed enum, so every code a mapper can emit must be one it accepts.
  it("emits only codes the real configuration result accepts", () => {
    const failure = ProductConfigurationResultSchema.options.find(
      (option) => option.shape.ok.value === false,
    );
    if (!failure || !("error" in failure.shape)) {
      throw new Error("The configuration result has no failure variant");
    }
    const accepted = new Set<string>(failure.shape.error.options);
    const { commands } = build();
    const emitted = [
      ...read.map((code) => commands.workspaceReadFailure(code)),
      ...["", "WORKSPACE_MUTATION_CONFLICT", "anything"].map((code) =>
        commands.workspaceReadFailure(code),
      ),
      ...command.map(([code]) => commands.workspaceCommandFailure(code)),
    ];
    for (const result of emitted) {
      expect(result.ok).toBe(false);
      if (!result.ok) expect(accepted).toContain(result.error);
    }
  });
});

describe("selected file", () => {
  it("is invalid with no window and no test file", async () => {
    const root = await scratch();
    const { commands, showOpenDialog } = build({ window: null });
    await expect(
      commands.selectedWorkspaceFile(approved(root), labels),
    ).resolves.toBe("invalid");
    expect(showOpenDialog).not.toHaveBeenCalled();
  });

  it("is cancelled when the owner cancels or picks other than one file", async () => {
    const root = await scratch();
    for (const dialog of [
      { canceled: true, filePaths: [] },
      { canceled: false, filePaths: [] },
      {
        canceled: false,
        filePaths: [path.join(root, "a"), path.join(root, "b")],
      },
    ]) {
      const { commands } = build({ dialog });
      await expect(
        commands.selectedWorkspaceFile(approved(root), labels),
      ).resolves.toBe("cancelled");
    }
  });

  it("asks from the workspace root with the given labels", async () => {
    const root = await scratch();
    const file = path.join(root, "dir", "a.txt");
    const { commands, showOpenDialog, state } = build({
      dialog: { canceled: false, filePaths: [file] },
    });
    await expect(
      commands.selectedWorkspaceFile(approved(root), labels),
    ).resolves.toBe("dir/a.txt");
    expect(showOpenDialog).toHaveBeenCalledWith(state.window, {
      title: "Choose a file",
      buttonLabel: "Choose",
      defaultPath: root,
      properties: ["openFile"],
      securityScopedBookmarks: false,
    });
  });

  it("refuses the root itself, a path outside it and a relative pick", async () => {
    const root = await scratch();
    const outside = await scratch();
    await writeFile(path.join(outside, "a.txt"), "x");
    for (const picked of [
      root,
      path.dirname(root),
      path.join(outside, "a.txt"),
      path.join(root, "..", "sibling.txt"),
      "relative.txt",
      "",
    ]) {
      const { commands } = build({
        dialog: { canceled: false, filePaths: [picked] },
      });
      await expect(
        commands.selectedWorkspaceFile(approved(root), labels),
      ).resolves.toBe("invalid");
    }
  });

  it("reports a link by its own path inside the root, never by its target", async () => {
    const root = await scratch();
    const outside = await scratch();
    await writeFile(path.join(outside, "target.txt"), "x");
    await mkdir(path.join(root, "dir"));
    await symlink(
      path.join(outside, "target.txt"),
      path.join(root, "dir", "link.txt"),
    );
    const { commands } = build({
      dialog: {
        canceled: false,
        filePaths: [path.join(root, "dir", "link.txt")],
      },
    });
    await expect(
      commands.selectedWorkspaceFile(approved(root), labels),
    ).resolves.toBe("dir/link.txt");
  });

  it("takes the test file only under FAROL_E2E and skips the dialog", async () => {
    const root = await scratch();
    const file = path.join(root, "e2e.txt");
    const on = build({
      window: null,
      env: { FAROL_E2E: "1", FAROL_E2E_WORKSPACE_FILE: file },
    });
    await expect(
      on.commands.selectedWorkspaceFile(approved(root), labels),
    ).resolves.toBe("e2e.txt");
    expect(on.showOpenDialog).not.toHaveBeenCalled();

    const off = build({
      window: null,
      env: { FAROL_E2E_WORKSPACE_FILE: file },
    });
    await expect(
      off.commands.selectedWorkspaceFile(approved(root), labels),
    ).resolves.toBe("invalid");
  });

  it("reads the environment and the window at the call", async () => {
    const root = await scratch();
    const file = path.join(root, "late.txt");
    const fixture = build({ window: null });
    fixture.state.env.FAROL_E2E = "1";
    fixture.state.env.FAROL_E2E_WORKSPACE_FILE = file;
    await expect(
      fixture.commands.selectedWorkspaceFile(approved(root), labels),
    ).resolves.toBe("late.txt");
  });
});

describe("picked file", () => {
  it("answers the absolute path chosen, inside the root or not", async () => {
    const root = await scratch();
    const chosen = path.join(root, "..", "elsewhere.txt");
    const { commands, showOpenDialog } = build({
      dialog: { canceled: false, filePaths: [chosen] },
    });
    // Go judges whether the path lies inside the folder.
    await expect(commands.pickedWorkspaceFile(root, labels)).resolves.toEqual({
      path: path.resolve(chosen),
    });
    expect(showOpenDialog).toHaveBeenCalledOnce();
  });

  it("is cancelled or invalid as the choice was", async () => {
    const root = await scratch();
    await expect(
      build({
        dialog: { canceled: true, filePaths: [] },
      }).commands.pickedWorkspaceFile(root, labels),
    ).resolves.toBe("cancelled");
    await expect(
      build({ window: null }).commands.pickedWorkspaceFile(root, labels),
    ).resolves.toBe("invalid");
    await expect(
      build({
        dialog: { canceled: false, filePaths: ["relative.txt"] },
      }).commands.pickedWorkspaceFile(root, labels),
    ).resolves.toBe("invalid");
  });
});

describe("verified workspace", () => {
  it("is not found with no configuration or an unknown id", async () => {
    const { commands } = build();
    expect(commands.verifiedProductWorkspace(workspaceId)).toEqual({
      status: "not_found",
    });
    const root = await scratch();
    const fixture = build({
      settings: settingsOf({
        root,
        generation: 3,
        verifiedRevision: 3,
        identity: true,
      }),
    });
    expect(
      fixture.commands.verifiedProductWorkspace(
        "00000000-0000-4000-8000-0000000000ff",
      ),
    ).toEqual({ status: "not_found" });
  });

  it("is verified only at the generation the verification names", async () => {
    const root = await scratch();
    const current = build({
      settings: settingsOf({
        root,
        generation: 3,
        verifiedRevision: 3,
        identity: true,
      }),
    });
    expect(
      current.commands.verifiedProductWorkspace(workspaceId),
    ).toMatchObject({ status: "verified", workspace: { workspaceId, root } });
    const stale = build({
      settings: settingsOf({
        root,
        generation: 4,
        verifiedRevision: 3,
        identity: true,
      }),
    });
    expect(stale.commands.verifiedProductWorkspace(workspaceId)).toEqual({
      status: "not_verified",
    });
  });

  it("refuses a workspace with no bound identity or no verification", async () => {
    const root = await scratch();
    for (const settings of [
      settingsOf({ root, generation: 3, verifiedRevision: 3, identity: false }),
      settingsOf({
        root,
        generation: 3,
        verifiedRevision: null,
        identity: true,
      }),
    ]) {
      const { commands } = build({ settings });
      expect(commands.verifiedProductWorkspace(workspaceId)).toEqual({
        status: "not_verified",
      });
    }
  });

  it("reads the current snapshot at each call", async () => {
    const root = await scratch();
    const fixture = build({
      settings: settingsOf({
        root,
        generation: 3,
        verifiedRevision: 3,
        identity: true,
      }),
    });
    expect(fixture.commands.verifiedProductWorkspace(workspaceId).status).toBe(
      "verified",
    );
    fixture.state.settings = settingsOf({
      root,
      generation: 4,
      verifiedRevision: 3,
      identity: true,
    });
    expect(fixture.commands.verifiedProductWorkspace(workspaceId).status).toBe(
      "not_verified",
    );
    fixture.state.settings = null;
    expect(fixture.commands.verifiedProductWorkspace(workspaceId).status).toBe(
      "not_found",
    );
  });
});

describe("list", () => {
  function core(root: string, extra: Record<string, unknown> = {}) {
    const rootRecord = { path: root, device: "1", inode: "2" };
    return {
      inspectSettingsWorkspace: vi.fn(async () => ({ root: rootRecord })),
      listSettingsWorkspace: vi.fn(async () => ({
        root: rootRecord,
        entries: ["a", "b/"],
        truncated: false,
        ...extra,
      })),
    };
  }
  const settingsAt = (root: string, generation = 5) =>
    settingsOf({ root, generation, verifiedRevision: null, identity: true });
  const target = (root: string) => ({ workspaceId, root });

  it("lists: entries and truncation pass through, the saved identity is ignored", async () => {
    const root = await scratch();
    for (const truncated of [false, true]) {
      const fake = core(root, { truncated });
      const { commands } = build({ core: fake, settings: settingsAt(root) });
      await expect(
        commands.listOwnerWorkspace(5, target(root), { device: "x" }, "sub"),
      ).resolves.toEqual({ ok: true, entries: ["a", "b/"], truncated });
      expect(fake.listSettingsWorkspace).toHaveBeenCalledWith(
        5,
        workspaceId,
        "sub",
      );
    }
  });

  it("lists: a missing core refuses and reports only when asked to", async () => {
    const root = await scratch();
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    const { commands } = build({ settings: settingsAt(root) });
    await expect(
      commands.listOwnerWorkspace(5, target(root), null, "."),
    ).resolves.toEqual({ ok: false, code: "WORKSPACE_READ_FAILED" });
    expect(warn).not.toHaveBeenCalled();
    await expect(
      commands.listOwnerWorkspace(5, target(root), null, ".", "settings.list"),
    ).resolves.toEqual({ ok: false, code: "WORKSPACE_READ_FAILED" });
    expect(JSON.parse(String(warn.mock.calls[0]![1]))).toMatchObject({
      action: "settings.list",
      stage: "go-unavailable",
    });
  });

  it("lists: a moved root or a changed generation is a root change and reports", async () => {
    const root = await scratch();
    const other = await scratch();
    const warn = vi.spyOn(console, "warn").mockImplementation(() => {});
    for (const initial of [
      { core: core(other), settings: settingsAt(root) },
      { core: core(root), settings: settingsAt(root, 6) },
      { core: core(root), settings: null },
    ]) {
      const { commands } = build(initial);
      await expect(
        commands.listOwnerWorkspace(
          5,
          target(root),
          null,
          ".",
          "settings.list",
        ),
      ).resolves.toEqual({ ok: false, code: "WORKSPACE_ROOT_CHANGED" });
    }
    expect(warn).toHaveBeenCalledTimes(3);
    expect(JSON.parse(String(warn.mock.calls[0]![1]))).toMatchObject({
      stage: "root-recheck",
      cause: "WORKSPACE_ROOT_CHANGED",
    });
  });

  it("lists: a refused Go call never selects the legacy executor", async () => {
    const root = await scratch();
    const fake = core(root);
    fake.listSettingsWorkspace.mockRejectedValue(new Error("boom"));
    const { commands, nativeWorkspace } = build({
      core: fake,
      settings: settingsAt(root),
    });
    await expect(
      commands.listOwnerWorkspace(5, target(root), null, "."),
    ).resolves.toEqual({ ok: false, code: "WORKSPACE_READ_FAILED" });
    expect(nativeWorkspace.execute).not.toHaveBeenCalled();
  });

  it("takes the Go core at the call, not at construction", async () => {
    const root = await scratch();
    const fixture = build({ settings: settingsAt(root) });
    await expect(
      fixture.commands.listOwnerWorkspace(5, target(root), null, "."),
    ).resolves.toMatchObject({ ok: false });
    fixture.state.core = core(root);
    await expect(
      fixture.commands.listOwnerWorkspace(5, target(root), null, "."),
    ).resolves.toMatchObject({ ok: true });
  });
});

describe("Codex agent check workspace", () => {
  const settings = settingsOf({
    root: "/workspace/primary",
    generation: 7,
    verifiedRevision: null,
    identity: true,
  });
  const descriptor = {
    workspaceId,
    root: "/workspace/primary",
    deniedPaths: [],
    approvedRoot: { path: "/workspace/primary", device: "1", inode: "2" },
  };
  const listRequest = {
    workspace: descriptor,
    operation: { kind: "workspace.list", relativePath: "." },
  } as never;

  it("keeps the native workspace only for the legacy build", () => {
    const { commands, nativeWorkspace } = build({ compiledGoCore: null });
    expect(commands.codexAgentCheckWorkspace(settings)).toBe(nativeWorkspace);
  });

  it("lists through the Go settings list in a Go build, at the check's generation", async () => {
    const core = {
      listSettingsWorkspace: vi.fn(async () => ({
        root: { path: "/workspace/primary", device: "1", inode: "2" },
        entries: ["a"],
        truncated: true,
      })),
    };
    const fixture = build({
      compiledGoCore: { go: true },
      core,
      settings,
    });
    const chosen = fixture.commands.codexAgentCheckWorkspace(settings);
    expect(chosen).toBeInstanceOf(GoSettingsListWorkspace);
    expect(chosen).not.toBe(fixture.nativeWorkspace);
    await expect(chosen.execute(listRequest)).resolves.toEqual({
      ok: true,
      value: { kind: "workspace.entries", entries: ["a"], truncated: true },
    });
    expect(core.listSettingsWorkspace).toHaveBeenCalledWith(
      7,
      workspaceId,
      ".",
    );
    expect(fixture.nativeWorkspace.execute).not.toHaveBeenCalled();
  });

  it("fails the list with a closed refusal and never reaches the native workspace", async () => {
    const fixture = build({
      compiledGoCore: { go: true },
      core: null,
      settings,
    });
    vi.spyOn(console, "warn").mockImplementation(() => {});
    const chosen = fixture.commands.codexAgentCheckWorkspace(settings);
    await expect(chosen.execute(listRequest)).resolves.toEqual({
      ok: false,
      error: { code: "WORKSPACE_HELPER_FAILED", retry: "never" },
    });
    expect(fixture.nativeWorkspace.execute).not.toHaveBeenCalled();
  });
});
