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
import type { DiscoveryCandidate } from "../../host/computer/discovery";
import { createCell } from "../../host/cell";
import { createWorkspaceHost, type WorkspaceHostPorts } from "./workspace";

// The workspace host over real temporary directories and a fixture standing in
// for main-process state. Every owner is read through a getter the test can
// change after the factory is built, so a test proves a value is taken at the
// call, not at construction. No window, dialog, settings file or reservation is
// real; the folder measurements are.

// The real calls, unless a test makes one of them hang.
vi.mock("node:fs/promises", async (importOriginal) => {
  const real = await importOriginal<typeof import("node:fs/promises")>();
  return { ...real, lstat: vi.fn(real.lstat), realpath: vi.fn(real.realpath) };
});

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

function fixture() {
  const state = {
    env: {} as Record<string, string | undefined>,
    window: { isDestroyed: () => false } as {
      isDestroyed: () => boolean;
    } | null,
    discovered: [] as DiscoveryCandidate[],
    dialogResponse: 1,
    dialogPaths: [] as string[],
    dialogCanceled: false,
  };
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
    window: () => state.window,
    showOpenDialog,
    showMessageBox,
    discoverExecutables,
    env: state.env,
  };
  return {
    state,
    showOpenDialog,
    showMessageBox,
    discoverExecutables,
    core,
    ports: ports as unknown as WorkspaceHostPorts,
    subject: createWorkspaceHost(ports as unknown as WorkspaceHostPorts),
  };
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

describe("selectedWorkspace on a volume that hangs", () => {
  afterEach(() => void vi.useRealTimers());

  // The next call of `name` does not settle until it is released. `begun`
  // settles once that call is made: the real calls before it take real time,
  // which the fake clock does not wait for.
  async function hang(name: "lstat" | "realpath", skip = 0) {
    const real =
      await vi.importActual<typeof import("node:fs/promises")>(
        "node:fs/promises",
      );
    let release = () => {};
    let begin = () => {};
    const released = new Promise<void>((resolve) => (release = resolve));
    const begun = new Promise<void>((resolve) => (begin = resolve));
    const mocked = vi.mocked(name === "lstat" ? lstat : realpath) as ReturnType<
      typeof vi.fn<(...args: unknown[]) => Promise<unknown>>
    >;
    const call = real[name] as (...args: unknown[]) => Promise<unknown>;
    for (let i = 0; i < skip; i += 1) mocked.mockImplementationOnce(call);
    mocked.mockImplementationOnce(async (...args) => {
      begin();
      await released;
      return call(...args);
    });
    return { release, begun };
  }

  // The answer, and whether it has come, under the fake clock.
  function watched<T>(pending: Promise<T>) {
    const seen: { answer?: T } = {};
    void pending.then((answer) => (seen.answer = answer));
    return seen;
  }

  for (const [step, name, skip] of [
    ["the first lstat", "lstat", 0],
    ["the realpath", "realpath", 0],
    ["the identity's lstat", "lstat", 1],
  ] as const)
    it(`refuses the pick after 10 s where ${step} never settles`, async () => {
      const root = await scratch();
      const other = await scratch();
      const identity = await identityOf(root);
      const s = fixture();
      s.state.dialogPaths = [root];
      const { release, begun } = await hang(name, skip);
      vi.useFakeTimers();
      const first = watched(s.subject.selectedWorkspace());
      await begun;
      await vi.advanceTimersByTimeAsync(9_999);
      expect(first.answer).toBeUndefined();
      await vi.advanceTimersByTimeAsync(1);
      await vi.waitFor(() => expect(first.answer).toBe("invalid"));
      vi.useRealTimers();

      // The same folder is refused at once, with no second measurement.
      vi.mocked(lstat).mockClear();
      vi.mocked(realpath).mockClear();
      expect(await s.subject.selectedWorkspace()).toBe("invalid");
      expect(lstat).not.toHaveBeenCalled();
      expect(realpath).not.toHaveBeenCalled();

      // Another folder is not held up by it.
      s.state.dialogPaths = [other];
      expect(await s.subject.selectedWorkspace()).toMatchObject({
        root: other,
      });

      // Once the call returns, the folder is measured again.
      release();
      s.state.dialogPaths = [root];
      await vi.waitFor(
        async () =>
          expect(await s.subject.selectedWorkspace()).toEqual({
            root,
            label: path.basename(root),
            rootIdentity: identity,
          }),
        { timeout: 10_000 },
      );
    });

  it("refuses every pick while two folders still hang", async () => {
    const [one, two, three] = [
      await scratch(),
      await scratch(),
      await scratch(),
    ];
    const s = fixture();
    const releases: (() => void)[] = [];
    for (const root of [one, two]) {
      s.state.dialogPaths = [root];
      const { release, begun } = await hang("lstat");
      releases.push(release);
      vi.useFakeTimers();
      const pick = watched(s.subject.selectedWorkspace());
      await begun;
      await vi.advanceTimersByTimeAsync(10_000);
      await vi.waitFor(() => expect(pick.answer).toBe("invalid"));
      vi.useRealTimers();
    }

    vi.mocked(lstat).mockClear();
    s.state.dialogPaths = [three];
    expect(await s.subject.selectedWorkspace()).toBe("invalid");
    expect(lstat).not.toHaveBeenCalled();

    // One call returns, and one hanging folder holds no other back.
    releases[0]!();
    await vi.waitFor(
      async () =>
        expect(await s.subject.selectedWorkspace()).toMatchObject({
          root: three,
        }),
      { timeout: 10_000 },
    );
    releases[1]!();
  });

  it("leaves no timer behind a pick that was measured", async () => {
    const root = await scratch();
    const s = fixture();
    s.state.dialogPaths = [root];
    vi.useFakeTimers();
    expect(await s.subject.selectedWorkspace()).toMatchObject({ root });
    expect(vi.getTimerCount()).toBe(0);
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
    } as unknown as WorkspaceHostPorts);
    expect(reads).toEqual([]);
  });
});
