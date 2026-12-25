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
  type ApprovedProductWorkspace,
} from "../../../src/pkg/product-settings/contract";
import { createWorkspaceCommands, type WorkspaceCommandPorts } from "./files";

// The owner-workspace commands over real temporary directories and a fixture
// standing in for main-process state. Every owner is read through a getter the
// test can change after the factory is built, so a test proves a value is taken
// at the call, not at construction. The dialog is a fake; the
// folders the picked file is measured against are real.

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

type Failure = { ok: false; error: string };

type Fixture = {
  window: object | null;
  dialog: { canceled: boolean; filePaths: string[] };
  env: Record<string, string | undefined>;
};

function build(initial: Partial<Fixture> = {}) {
  const state: Fixture = {
    window: {},
    dialog: { canceled: false, filePaths: [] },
    env: {},
    ...initial,
  };
  const failure = vi.fn((error: string): Failure => ({ ok: false, error }));
  const showOpenDialog = vi.fn(async () => state.dialog);
  const ports = {
    configurationFailure: failure,
    window: () => state.window,
    showOpenDialog,
    env: state.env,
  } as unknown as WorkspaceCommandPorts;
  return {
    state,
    failure,
    showOpenDialog,
    commands: createWorkspaceCommands(ports),
  };
}

function approved(root: string): ApprovedProductWorkspace {
  return {
    workspaceId: "00000000-0000-4000-8000-000000000001",
    root,
    label: "Primary",
    access: "read",
    excludedPaths: [],
  };
}

const labels = { title: "Choose a file", buttonLabel: "Choose" } as const;

describe("failure mappers", () => {
  const read = [
    "WORKSPACE_PATH_REFUSED",
    "WORKSPACE_PATH_EXCLUDED",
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
  const unapproved = [
    "COMPUTER_AUTHORITY_STORE_UNAVAILABLE",
    "COMPUTER_APPROVAL_STORE_UNAVAILABLE",
    "COMPUTER_APPROVAL_NOT_FOUND",
    "COMPUTER_APPROVAL_INVALID",
    "AUTHORITY_OWNER_MISMATCH",
    "AUTHORITY_COMPUTER_MISMATCH",
    "AUTHORITY_EXPIRED",
    "AUTHORITY_CAPABILITY_DENIED",
    "AUTHORITY_PATH_DENIED",
  ];
  it.each(unapproved)("no read was tried under %s", (code) => {
    const { commands } = build();
    expect(commands.workspaceReadFailure(code)).toEqual({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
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
      ...[...read, ...unapproved].map((code) =>
        commands.workspaceReadFailure(code),
      ),
      ...["", "WORKSPACE_MUTATION_CONFLICT", "anything"].map((code) =>
        commands.workspaceReadFailure(code),
      ),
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
