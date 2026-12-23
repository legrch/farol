import {
  lstat,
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
import type { DiscoveryCandidate } from "../host/discovery";
import { createCell } from "../host/cell";
import { createWorkspaceHost, type WorkspaceHostPorts } from "./workspace";

// The workspace host over real temporary directories and a fixture standing in
// for main-process state. Every owner is read through a getter the test can
// change after the factory is built, so a test proves a value is taken at the
// call, not at construction. No window, dialog, settings file or reservation is
// real; the folder measurements are.

const roots: string[] = [];

async function scratch(): Promise<string> {
  // Resolved: the system temp path may itself be reached through a link.
  const made = await realpath(await mkdtemp(path.join(os.tmpdir(), "ws-")));
  roots.push(made);
  return made;
}

afterEach(async () => {
  await Promise.all(
    roots.splice(0).map((root) => rm(root, { recursive: true, force: true })),
  );
  vi.restoreAllMocks();
});

async function identityOf(root: string) {
  const measured = await lstat(root, { bigint: true });
  return { device: String(measured.dev), inode: String(measured.ino) };
}

type Reply = {
  status: "done" | "refused" | "unknown";
  code?: string;
  answer?: {
    status: string;
    settled: boolean;
    withdrawn: boolean;
    vanished: number;
    drifts: string[];
    unmeasured: string[];
    code?: string;
  };
};

function answered(
  status: "done" | "refused",
  found: Partial<NonNullable<Reply["answer"]>> = {},
): Reply {
  const answer = {
    status,
    settled: status === "done",
    withdrawn: status === "done",
    vanished: 0,
    drifts: [],
    unmeasured: [],
    ...found,
  };
  return { status, ...(found.code ? { code: found.code } : {}), answer };
}

function fixture(log: string[] = []) {
  const state = {
    reply: answered("done"),
    served: true,
    closed: false,
    occupiedConnector: false,
    editing: false,
    agentActive: false,
    connectorRunning: false,
    admitted: true,
    env: {} as Record<string, string | undefined>,
    window: { isDestroyed: () => false } as {
      isDestroyed: () => boolean;
    } | null,
    discovered: [] as DiscoveryCandidate[],
    dialogResponse: 1,
    dialogPaths: [] as string[],
    dialogCanceled: false,
  };
  const link = {
    ask: vi.fn(async (method: string, _body: unknown) => {
      log.push(method);
      return state.reply;
    }),
  };
  const withReservation = vi.fn(
    async (kind: string, work: () => Promise<unknown>) => {
      log.push(`reserve:${kind}`);
      if (!state.admitted) return { admitted: false, heldBy: "connect" };
      const value = await work();
      log.push("release");
      return { admitted: true, value };
    },
  );
  const showOpenDialog = vi.fn(async (_owner: unknown, _options: unknown) => ({
    canceled: state.dialogCanceled,
    filePaths: state.dialogPaths,
  }));
  const showMessageBox = vi.fn(async (_owner: unknown, _options: unknown) => ({
    response: state.dialogResponse,
  }));
  const discoverExecutables = vi.fn(async (_kind: string) => ({
    candidates: state.discovered,
    searched: [],
  }));
  const core = { codexDiscovery: { discover: vi.fn() } };
  const ports = {
    desktopGoCore: () => core,
    folderLink: () => (state.served ? link : null),
    authorityTransitions: { withReservation },
    desktopAdmission: {
      closed: () => state.closed,
      occupied: (kind: string) =>
        (kind === "connector-task" && state.occupiedConnector) ||
        (kind === "workspace-mutation" && state.editing),
    },
    codexAgentOperationActive: () => state.agentActive,
    secureMcpConnectorRuntime: () => ({
      isRunning: () => state.connectorRunning,
    }),
    window: () => state.window,
    showOpenDialog,
    showMessageBox,
    discoverExecutables,
    env: state.env,
  };
  return {
    state,
    log,
    link,
    withReservation,
    showOpenDialog,
    showMessageBox,
    discoverExecutables,
    core,
    ports: ports as unknown as WorkspaceHostPorts,
    subject: createWorkspaceHost(ports as unknown as WorkspaceHostPorts),
  };
}

function warnings() {
  return vi.spyOn(console, "warn").mockImplementation(() => undefined);
}

describe("measuredRootIdentity", () => {
  it("measures the device and inode of a directory, as decimal strings", async () => {
    const root = await scratch();
    const { subject } = fixture();
    const measured = await subject.measuredRootIdentity(root);
    expect(measured).toEqual(await identityOf(root));
    expect(measured).toEqual({
      device: expect.stringMatching(/^\d+$/),
      inode: expect.stringMatching(/^\d+$/),
    });
  });

  it("measures nothing for a regular file, a missing path or a link to a directory", async () => {
    const root = await scratch();
    const file = path.join(root, "file");
    await writeFile(file, "x");
    await mkdir(path.join(root, "real"));
    await symlink(path.join(root, "real"), path.join(root, "link"));
    const { subject } = fixture();
    expect(await subject.measuredRootIdentity(file)).toBeNull();
    expect(
      await subject.measuredRootIdentity(path.join(root, "gone")),
    ).toBeNull();
    // lstat does not follow: a link is not a directory it can approve.
    expect(
      await subject.measuredRootIdentity(path.join(root, "link")),
    ).toBeNull();
  });
});

describe("withdrawDriftedWorkspaceChecksAtLaunch", () => {
  const drift = (found: object) =>
    "FAROL_WORKSPACE_ROOT_DRIFT:" + JSON.stringify(found);

  it("asks Go once, inside the authority reservation, and resumes when settled", async () => {
    const warn = warnings();
    const s = fixture();
    expect(await s.subject.withdrawDriftedWorkspaceChecksAtLaunch()).toBe(true);
    expect(s.log).toEqual([
      "reserve:authority-change",
      "computer.folder.withdraw",
      "release",
    ]);
    expect(warn).not.toHaveBeenCalled();
  });

  it("passes what only the desktop knows", async () => {
    const s = fixture();
    Object.assign(s.state, {
      closed: true,
      agentActive: true,
      editing: true,
      connectorRunning: true,
    });
    await s.subject.withdrawDriftedWorkspaceChecksAtLaunch();
    expect(s.link.ask.mock.calls[0]![1]).toEqual({
      facts: { agent: true, connecting: true, closed: true, editing: true },
    });
  });

  it("names each drift and the vanished folders Go withdrew", async () => {
    const warn = warnings();
    const s = fixture();
    s.state.reply = answered("done", {
      drifts: ["device-renumbered", "unmeasured"],
      vanished: 1,
    });
    expect(await s.subject.withdrawDriftedWorkspaceChecksAtLaunch()).toBe(true);
    expect(warn.mock.calls.map(([line]) => line)).toEqual([
      `FAROL_WORKSPACE_ROOT_OBSERVED:${JSON.stringify({ drift: "device-renumbered" })}`,
      `FAROL_WORKSPACE_ROOT_OBSERVED:${JSON.stringify({ drift: "unmeasured" })}`,
      drift({ workspaces: 1, withdrawn: true }),
    ]);
  });

  it("does not resume when Go left a vanished folder's evidence", async () => {
    const warn = warnings();
    const s = fixture();
    s.state.reply = answered("refused", {
      code: "CONNECTOR_STOP_REQUIRED",
      vanished: 1,
    });
    expect(await s.subject.withdrawDriftedWorkspaceChecksAtLaunch()).toBe(
      false,
    );
    expect(warn).toHaveBeenCalledWith(
      drift({
        workspaces: 1,
        withdrawn: false,
        code: "CONNECTOR_STOP_REQUIRED",
      }),
    );
  });

  it.each([
    [
      "the answer was lost",
      { status: "unknown" } as Reply,
      "SETTINGS_WRITE_FAILED",
    ],
    [
      "the call was refused",
      { status: "refused", code: "SETTINGS_UNAVAILABLE" } as Reply,
      "SETTINGS_UNAVAILABLE",
    ],
  ])("neither resumes nor asks again when %s", async (_name, reply, code) => {
    const warn = warnings();
    const s = fixture();
    s.state.reply = reply;
    expect(await s.subject.withdrawDriftedWorkspaceChecksAtLaunch()).toBe(
      false,
    );
    expect(s.link.ask).toHaveBeenCalledOnce();
    expect(warn).toHaveBeenCalledWith(
      drift({ workspaces: 0, withdrawn: false, code }),
    );
  });

  it("does not resume without a core", async () => {
    const warn = warnings();
    const s = fixture();
    s.state.served = false;
    expect(await s.subject.withdrawDriftedWorkspaceChecksAtLaunch()).toBe(
      false,
    );
    expect(warn).toHaveBeenCalledWith(
      drift({
        workspaces: 0,
        withdrawn: false,
        code: "SETTINGS_UNAVAILABLE",
      }),
    );
  });

  it("asks nothing while another authority change holds the reservation", async () => {
    const warn = warnings();
    const s = fixture();
    s.state.admitted = false;
    expect(await s.subject.withdrawDriftedWorkspaceChecksAtLaunch()).toBe(
      false,
    );
    expect(s.log).toEqual(["reserve:authority-change"]);
    expect(warn).toHaveBeenCalledWith(
      drift({
        workspaces: 0,
        withdrawn: false,
        code: "AUTHORITY_CHANGE_IN_PROGRESS",
      }),
    );
  });
});

describe("selectedWorkspace", () => {
  it("is cancelled by the e2e cancel seam before any dialog or path is read", async () => {
    const s = fixture();
    Object.assign(s.state.env, {
      FAROL_E2E: "1",
      FAROL_E2E_CANCEL_WORKSPACE_PICKER: "1",
      FAROL_E2E_WORKSPACE_ROOT: "/ignored",
    });
    expect(await s.subject.selectedWorkspace()).toBe("cancelled");
    expect(s.showOpenDialog).not.toHaveBeenCalled();
  });

  it("ignores the e2e seams unless the e2e switch is on", async () => {
    const s = fixture();
    Object.assign(s.state.env, {
      FAROL_E2E_CANCEL_WORKSPACE_PICKER: "1",
      FAROL_E2E_WORKSPACE_ROOT: "/ignored",
    });
    s.state.window = null;
    expect(await s.subject.selectedWorkspace()).toBe("invalid");
    expect(s.showOpenDialog).not.toHaveBeenCalled();
  });

  it("takes the e2e root without a dialog, with its resolved path, label and identity", async () => {
    const root = await scratch();
    const s = fixture();
    Object.assign(s.state.env, {
      FAROL_E2E: "1",
      FAROL_E2E_WORKSPACE_ROOT: root,
    });
    expect(await s.subject.selectedWorkspace()).toEqual({
      root,
      label: path.basename(root),
      rootIdentity: await identityOf(root),
    });
    expect(s.showOpenDialog).not.toHaveBeenCalled();
  });

  it("is invalid without a window when no e2e root is given", async () => {
    const s = fixture();
    s.state.window = null;
    expect(await s.subject.selectedWorkspace()).toBe("invalid");
    expect(s.showOpenDialog).not.toHaveBeenCalled();
  });

  it("reads the window at the call, not when the host was built", async () => {
    const root = await scratch();
    const s = fixture();
    s.state.window = null;
    s.state.dialogPaths = [root];
    expect(await s.subject.selectedWorkspace()).toBe("invalid");
    s.state.window = { isDestroyed: () => false };
    expect(await s.subject.selectedWorkspace()).toMatchObject({ root });
  });

  it("is cancelled when the owner cancels, chooses none or chooses several", async () => {
    const one = await scratch();
    const two = await scratch();
    const s = fixture();
    s.state.dialogCanceled = true;
    s.state.dialogPaths = [one];
    expect(await s.subject.selectedWorkspace()).toBe("cancelled");
    s.state.dialogCanceled = false;
    s.state.dialogPaths = [];
    expect(await s.subject.selectedWorkspace()).toBe("cancelled");
    s.state.dialogPaths = [one, two];
    expect(await s.subject.selectedWorkspace()).toBe("cancelled");
  });

  it("asks the owner for exactly one folder, through the main window", async () => {
    const root = await scratch();
    const s = fixture();
    s.state.dialogPaths = [root];
    await s.subject.selectedWorkspace();
    expect(s.showOpenDialog).toHaveBeenCalledWith(s.state.window, {
      title: "Choose a workspace",
      buttonLabel: "Add Workspace",
      properties: ["openDirectory"],
      securityScopedBookmarks: false,
    });
  });

  it("returns the one chosen folder, resolved, with its label and measured identity", async () => {
    const root = await scratch();
    const s = fixture();
    s.state.dialogPaths = [root];
    expect(await s.subject.selectedWorkspace()).toEqual({
      root,
      label: path.basename(root),
      rootIdentity: await identityOf(root),
    });
  });

  it("refuses a relative path, a file, a link, and a stale path that has since vanished", async () => {
    const root = await scratch();
    const file = path.join(root, "file");
    await writeFile(file, "x");
    await mkdir(path.join(root, "real"));
    await symlink(path.join(root, "real"), path.join(root, "link"));
    const s = fixture();
    for (const refused of [
      "relative/path",
      file,
      path.join(root, "link"),
      path.join(root, "vanished"),
    ]) {
      s.state.dialogPaths = [refused];
      expect(await s.subject.selectedWorkspace()).toBe("invalid");
    }
  });

  it("uses the filesystem root's own name as the label when it has no base name", async () => {
    const s = fixture();
    s.state.dialogPaths = ["/"];
    expect(await s.subject.selectedWorkspace()).toMatchObject({
      root: "/",
      label: "/",
    });
  });
});

describe("reverifyDiscoveredCandidate", () => {
  const candidate = (
    path: string,
    verdict: DiscoveryCandidate["verdict"],
  ): DiscoveryCandidate => ({
    requestedPath: path,
    path,
    source: "homebrew",
    origin: "unknown",
    verdict,
  });

  it("refuses a candidate that an unfinished search did not reach", async () => {
    const s = fixture();
    s.discoverExecutables.mockResolvedValueOnce({
      candidates: [],
      searched: [],
      incomplete: true,
    } as never);
    expect(
      await s.subject.reverifyDiscoveredCandidate("codex", "/bin/codex"),
    ).toBe("stale");
    expect(s.showMessageBox).not.toHaveBeenCalled();
  });

  it("accepts a path discovery still offers, after discovering again itself", async () => {
    const s = fixture();
    const offered = candidate("/bin/codex", "offer");
    s.state.discovered = [offered];
    expect(
      await s.subject.reverifyDiscoveredCandidate("codex", "/bin/codex"),
    ).toBe(offered);
    expect(s.discoverExecutables).toHaveBeenCalledWith("codex", s.core);
    expect(s.showMessageBox).not.toHaveBeenCalled();
  });

  it("calls a path discovery no longer lists, or now refuses, stale", async () => {
    const s = fixture();
    s.state.discovered = [
      candidate("/bin/other", "offer"),
      candidate("/bin/old", "refused"),
    ];
    expect(
      await s.subject.reverifyDiscoveredCandidate("codex", "/bin/codex"),
    ).toBe("stale");
    expect(
      await s.subject.reverifyDiscoveredCandidate("codex", "/bin/old"),
    ).toBe("stale");
  });

  it("uses an untrusted candidate only after the owner confirms the main-process dialog", async () => {
    const s = fixture();
    const untrusted = candidate("/opt/codex", "needs-owner-choice");
    s.state.discovered = [untrusted];
    s.state.dialogResponse = 1;
    expect(
      await s.subject.reverifyDiscoveredCandidate("codex", "/opt/codex"),
    ).toBe(untrusted);
    expect(s.showMessageBox).toHaveBeenCalledWith(s.state.window, {
      type: "warning",
      buttons: ["Cancel", "Use this file"],
      defaultId: 0,
      cancelId: 0,
      message: "Use a Codex that is not confirmed as signed by OpenAI?",
      detail:
        "/opt/codex\n\nFarol could not confirm where this file came from. Continue only if you placed it there yourself.",
    });
  });

  it("names the tunnel-client in its own question", async () => {
    const s = fixture();
    s.state.discovered = [candidate("/opt/tunnel", "needs-owner-choice")];
    await s.subject.reverifyDiscoveredCandidate("tunnel-client", "/opt/tunnel");
    expect(s.showMessageBox).toHaveBeenCalledWith(
      s.state.window,
      expect.objectContaining({
        message: "Use a tunnel-client that does not match the reviewed build?",
      }),
    );
  });

  it("declines an untrusted candidate when the owner cancels or dismisses the dialog", async () => {
    const s = fixture();
    s.state.discovered = [candidate("/opt/codex", "needs-owner-choice")];
    for (const response of [0, 7, -1]) {
      s.state.dialogResponse = response;
      expect(
        await s.subject.reverifyDiscoveredCandidate("codex", "/opt/codex"),
      ).toBe("declined");
    }
  });

  it("declines when there is no window, or it was destroyed while discovery ran", async () => {
    const s = fixture();
    s.state.discovered = [candidate("/opt/codex", "needs-owner-choice")];
    s.state.window = null;
    expect(
      await s.subject.reverifyDiscoveredCandidate("codex", "/opt/codex"),
    ).toBe("declined");
    // The window is read after discovery, so one that goes away meanwhile
    // can never confirm.
    const living = createCell(true);
    s.state.window = { isDestroyed: () => !living.get() };
    s.discoverExecutables.mockImplementationOnce(async () => {
      living.set(false);
      return { candidates: s.state.discovered, searched: [] };
    });
    expect(
      await s.subject.reverifyDiscoveredCandidate("codex", "/opt/codex"),
    ).toBe("declined");
    expect(s.showMessageBox).not.toHaveBeenCalled();
  });

  it("declines when the dialog itself cannot be shown", async () => {
    const s = fixture();
    s.state.discovered = [candidate("/opt/codex", "needs-owner-choice")];
    s.showMessageBox.mockRejectedValueOnce(new Error("window gone"));
    expect(
      await s.subject.reverifyDiscoveredCandidate("codex", "/opt/codex"),
    ).toBe("declined");
  });
});

describe("construction", () => {
  it("reads no owner when it is built", () => {
    const reads: string[] = [];
    const base = fixture().ports;
    const spy = (name: string, value: unknown) => () => {
      reads.push(name);
      return value;
    };
    createWorkspaceHost({
      ...base,
      folderLink: spy("link", null),
      window: spy("window", null),
      secureMcpConnectorRuntime: spy("connector", null),
      codexAgentOperationActive: spy("agent", false) as () => boolean,
    } as unknown as WorkspaceHostPorts);
    expect(reads).toEqual([]);
  });
});
