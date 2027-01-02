import { EventEmitter } from "node:events";
import { PassThrough, Writable } from "node:stream";
import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StartAbandoned } from "./abandon.ts";
import { Client } from "../client.ts";
import { unstatedProfile } from "../channel/handshake.ts";
import type { NativeCoreLaunch } from "./launch.ts";
import { engineEnvironment, spawnCore } from "./spawn.ts";

vi.mock("node:child_process", () => ({ spawn: vi.fn() }));

// A simulated child proves launch mapping and resource lifetime only. It does
// not prove native profile identity, actual process cleanup or Go admission.
function fixture(closeOnEnd = true) {
  const child = Object.assign(new EventEmitter(), {
    pid: 123,
    exitCode: null,
    signalCode: null,
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
    kill: vi.fn(() => true),
  });
  if (closeOnEnd)
    child.stdin.once("finish", () => child.emit("close", 0, null));
  vi.mocked(spawn).mockReturnValue(
    child as unknown as ChildProcessWithoutNullStreams,
  );
  const handshake = vi.spyOn(Client.prototype, "handshake").mockResolvedValue({
    protocolMajor: 1,
    protocolMinor: 0,
    buildId: "test",
    profileId: "profile",
    backendGeneration: "generation",
    capabilities: [],
    maxFrameBytes: 1048576,
  });
  const native: NativeCoreLaunch = {
    stateDirectory: "/private/state",
    home: "/Users/owner",
    ownerId: "owner",
    computerId: "computer",
  };
  return { child, handshake, native };
}
const failure = (work: Promise<unknown>) =>
  work.then(
    () => undefined,
    (error: unknown) => error,
  );

afterEach(() => {
  vi.restoreAllMocks();
  vi.clearAllMocks();
  vi.useRealTimers();
});

describe("inherited Shell startup metadata", () => {
  function setup(pipe: Writable = new PassThrough()) {
    const f = fixture();
    Object.assign(f.child, {
      stdio: [f.child.stdin, f.child.stdout, f.child.stderr, pipe],
    });
    const native: NativeCoreLaunch = {
      ...f.native,
      hostLifetimeId: "host-one",
      childLaunchId: "child-one",
      shellMetadata: Buffer.from("synthetic startup metadata"),
    };
    return { ...f, native, pipe };
  }
  it("starts the engine without another trust store", () => {
    const given = {
      PATH: "/bin",
      TZ: "Europe/Lisbon",
      SSL_CERT_FILE: "/other.pem",
      FAROL_DESKTOP_BUILD_ENVIRONMENT: "dev",
      SSL_CERT_DIR: "/other",
    };
    expect(engineEnvironment(given)).toEqual({
      PATH: "/bin",
      TZ: "Europe/Lisbon",
    });
    expect(given.SSL_CERT_FILE).toBe("/other.pem");
  });
  it("copies bytes to descriptor 3 once, before the same child handshake", async () => {
    const f = setup();
    const chunks: Buffer[] = [];
    f.pipe.on("data", (bytes: Buffer) => chunks.push(bytes));
    const pending = spawnCore(
      "/owned/backend",
      "profile",
      "test",
      1000,
      f.native,
    );
    f.native.shellMetadata!.fill(0);
    const client = await pending;
    expect(Buffer.concat(chunks).toString()).toBe("synthetic startup metadata");
    expect(vi.mocked(spawn).mock.calls[0]?.[1]).toContain("--shell-support-fd");
    expect(vi.mocked(spawn).mock.calls[0]?.[2]).toEqual({
      env: engineEnvironment(process.env),
      stdio: ["pipe", "pipe", "pipe", "pipe"],
    });
    expect(JSON.stringify(vi.mocked(spawn).mock.calls)).not.toContain(
      "synthetic startup metadata",
    );
    expect(f.handshake).toHaveBeenCalledTimes(1);
    expect(f.child.stdin.readableLength).toBe(0);
    expect(() =>
      f.pipe.emit("error", new Error("late private diagnostic")),
    ).not.toThrow();
    await client.close();
    expect(spawn).toHaveBeenCalledTimes(1);
  });
  it("preserves Shell descriptor 3 with the optional selected-read arguments", async () => {
    const f = setup();
    const client = await spawnCore("/owned/backend", "profile", "test", 1000, {
      ...f.native,
      codexRead: { hostId: "codex", trustedTemp: "/app/tmp" },
    });
    const args = vi.mocked(spawn).mock.calls[0]![1]!;
    expect(args.slice(-6)).toEqual([
      "--codex-read-host",
      "codex",
      "--codex-read-temp",
      "/app/tmp",
      "--shell-support-fd",
      "3",
    ]);
    expect(vi.mocked(spawn).mock.calls[0]![2]).toEqual({
      env: engineEnvironment(process.env),
      stdio: ["pipe", "pipe", "pipe", "pipe"],
    });
    await client.close();
  });
  it("rejects a missing lifetime or oversized metadata before spawn", async () => {
    for (const override of [
      { hostLifetimeId: undefined, childLaunchId: undefined },
      { shellMetadata: Buffer.alloc(0) },
      { shellMetadata: Buffer.alloc(256 * 1024 + 1) },
    ]) {
      vi.mocked(spawn).mockClear();
      const f = setup();
      const input = { ...f.native, ...override } as NativeCoreLaunch;
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, input),
      ).rejects.toMatchObject({ code: "invalid_shell_launch_metadata" });
      expect(spawn).not.toHaveBeenCalled();
    }
  });
  it("closes only the original child when delivery fails", async () => {
    const pipe = new Writable({
      write(_bytes, _encoding, done) {
        done(new Error("private failure"));
      },
    });
    const f = setup(pipe);
    await expect(
      spawnCore("/owned/backend", "profile", "test", 1000, f.native),
    ).rejects.toMatchObject({ code: "shell_metadata_delivery_failed" });
    expect(f.handshake).not.toHaveBeenCalled();
    expect(spawn).toHaveBeenCalledTimes(1);
  });
  it("bounds a stalled write without renewing startup", async () => {
    vi.useFakeTimers();
    const f = setup(
      new Writable({
        write() {
          /* Deliberately never acknowledge. */
        },
      }),
    );
    const rejected = expect(
      spawnCore("/owned/backend", "profile", "test", 100, f.native),
    ).rejects.toMatchObject({ code: "shell_metadata_delivery_failed" });
    await vi.advanceTimersByTimeAsync(101);
    await rejected;
    expect(f.handshake).not.toHaveBeenCalled();
    expect(spawn).toHaveBeenCalledTimes(1);
  });
  it("subtracts delivery time from the original handshake budget", async () => {
    vi.useFakeTimers();
    const f = setup(
      new Writable({
        write(_bytes, _encoding, done) {
          setTimeout(done, 25);
        },
      }),
    );
    const pending = spawnCore(
      "/owned/backend",
      "profile",
      "test",
      100,
      f.native,
    );
    await vi.advanceTimersByTimeAsync(25);
    const client = await pending;
    expect(f.handshake.mock.calls[0]?.[1]).toBeGreaterThan(0);
    expect(f.handshake.mock.calls[0]?.[1]).toBeLessThanOrEqual(75);
    // What the delivery took is not taken from a start that says it reads.
    expect(f.handshake.mock.calls[0]?.[2]).toBe(100);
    await client.close();
  });
});

describe("native backend launch binding", () => {
  it("names the state directory and the native identity alone", async () => {
    const { native } = fixture();
    const client = await spawnCore(
      "/owned/backend",
      unstatedProfile,
      "test",
      1000,
      native,
    );
    expect(spawn).toHaveBeenCalledExactlyOnceWith(
      "/owned/backend",
      [
        "serve",
        "--state-directory",
        "/private/state",
        "--owner",
        "owner",
        "--computer",
        "computer",
        "--home",
        "/Users/owner",
      ],
      {
        env: engineEnvironment(process.env),
        stdio: ["pipe", "pipe", "pipe"],
      },
    );
    await client.close();
    await client.close();
    expect(client.cleanupState).toBe("confirmed");
  });

  it("names only the settings to check, and shakes hands for that profile", async () => {
    const { handshake } = fixture();
    const client = await spawnCore(
      "/owned/backend",
      "settings-check",
      "test",
      1000,
      {
        checkSettings: "/private/state",
      },
    );
    expect(spawn).toHaveBeenCalledExactlyOnceWith(
      "/owned/backend",
      ["serve", "--check-settings", "/private/state"],
      {
        env: engineEnvironment(process.env),
        stdio: ["pipe", "pipe", "pipe"],
      },
    );
    expect(handshake.mock.calls[0]?.[0]).toMatchObject({
      profileId: "settings-check",
    });
    await client.close();
  });

  it("refuses a start that is both a settings check and a launch", async () => {
    const { native } = fixture();
    const beforeSpawn = vi.fn();
    const check = { checkSettings: "/private/state" };
    for (const start of [
      { ...native, ...check, beforeSpawn },
      Object.assign(Object.create(check) as typeof check, native),
    ])
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, start),
      ).rejects.toMatchObject({ code: "invalid_native_launch" });
    expect(beforeSpawn).not.toHaveBeenCalled();
    expect(spawn).not.toHaveBeenCalled();
  });

  it("tells the caller before it spawns, and spawns nothing when that refuses", async () => {
    const { native } = fixture();
    const refusal = new Error("not now");
    const beforeSpawn = vi.fn(() => {
      throw refusal;
    });
    await expect(
      spawnCore("/owned/backend", "profile", "test", 1000, {
        ...native,
        beforeSpawn,
      }),
    ).rejects.toBe(refusal);
    expect(beforeSpawn).toHaveBeenCalledTimes(1);
    expect(spawn).not.toHaveBeenCalled();
  });

  it.each(["state", undefined])(
    "refuses a state directory that is no absolute path: %s",
    async (stateDirectory) => {
      const { native } = fixture();
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, {
          ...native,
          stateDirectory,
        } as NativeCoreLaunch),
      ).rejects.toMatchObject({ code: "invalid_native_launch" });
      expect(spawn).not.toHaveBeenCalled();
    },
  );

  it.each(["invalid identity", "", undefined])(
    "rejects malformed owner %s before spawning",
    async (ownerId) => {
      const { native } = fixture();
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, {
          ...native,
          ownerId,
        } as NativeCoreLaunch),
      ).rejects.toMatchObject({ code: "invalid_native_launch" });
      expect(spawn).not.toHaveBeenCalled();
    },
  );

  it("cleans the exact child after known handshake refusal", async () => {
    const { native, handshake } = fixture();
    const original = new Error("handshake refused");
    handshake.mockRejectedValue(original);
    await expect(
      spawnCore("/owned/backend", "profile", "test", 1000, native),
    ).rejects.toBe(original);
    expect(spawn).toHaveBeenCalledTimes(1);
  });
});

describe("optional trusted Codex read launch", () => {
  it.each([undefined, { hostId: "codex" as const, trustedTemp: "/app/tmp" }])(
    "maps only the explicit pair %j without another pipe",
    async (codexRead) => {
      const f = fixture();
      const client = await spawnCore(
        "/owned/backend",
        "profile",
        "test",
        1000,
        {
          ...f.native,
          ...(codexRead ? { codexRead } : {}),
        },
      );
      const args = vi.mocked(spawn).mock.calls[0]![1]!;
      expect(args.includes("--codex-read-host")).toBe(codexRead !== undefined);
      expect(args.includes("--codex-read-temp")).toBe(codexRead !== undefined);
      if (codexRead)
        expect(args.slice(-4)).toEqual([
          "--codex-read-host",
          "codex",
          "--codex-read-temp",
          "/app/tmp",
        ]);
      expect(vi.mocked(spawn).mock.calls[0]![2]).toEqual({
        env: engineEnvironment(process.env),
        stdio: ["pipe", "pipe", "pipe"],
      });
      await client.close();
    },
  );

  it.each([
    null,
    true,
    {},
    { hostId: "other", trustedTemp: "/app/tmp" },
    { hostId: "codex" },
    { hostId: "codex", trustedTemp: 7 },
    { hostId: "codex", trustedTemp: "/app/tmp", threadId: "other" },
    { hostId: "codex", trustedTemp: "/app/tmp", [Symbol("extra")]: true },
  ])(
    "refuses malformed adapter input before spawning: %j",
    async (codexRead) => {
      const f = fixture();
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, {
          ...f.native,
          codexRead,
        } as NativeCoreLaunch),
      ).rejects.toMatchObject({ code: "invalid_codex_read_launch" });
      expect(spawn).not.toHaveBeenCalled();
    },
  );

  it.each(["selection", "hostId", "trustedTemp"])(
    "refuses %s accessors without invoking them",
    async (field) => {
      const f = fixture();
      const get = vi.fn(() => {
        throw new Error("Accessor must remain uncalled");
      });
      const codexRead = { hostId: "codex", trustedTemp: "/app/tmp" };
      const native = { ...f.native, codexRead };
      Object.defineProperty(
        field === "selection" ? native : codexRead,
        field === "selection" ? "codexRead" : field,
        { get },
      );
      await expect(
        spawnCore(
          "/owned/backend",
          "profile",
          "test",
          1000,
          native as NativeCoreLaunch,
        ),
      ).rejects.toMatchObject({ code: "invalid_codex_read_launch" });
      expect(get).not.toHaveBeenCalled();
      expect(spawn).not.toHaveBeenCalled();
    },
  );

  it("keeps Go path validation on the backend boundary", async () => {
    const f = fixture();
    const client = await spawnCore("/owned/backend", "profile", "test", 1000, {
      ...f.native,
      codexRead: { hostId: "codex", trustedTemp: "relative" },
    });
    expect(vi.mocked(spawn).mock.calls[0]![1]!.slice(-2)).toEqual([
      "--codex-read-temp",
      "relative",
    ]);
    await client.close();
  });
});

describe("retired recovery launch mode", () => {
  it.each([
    { startupMode: "recovery" },
    { startupMode: "other" },
    { startupMode: null },
    { startupMode: "fresh", previousHostDrainConfirmed: true },
    { startupMode: "fresh", previousHostDrainConfirmed: "false" },
    { startupMode: "fresh", hostLifetimeId: undefined },
    { startupMode: "fresh", childLaunchId: undefined },
  ])(
    "refuses an unsupported or contradictory startup mode before spawning: %j",
    async (override) => {
      const f = fixture();
      const native = {
        ...f.native,
        hostLifetimeId: "startup-host",
        childLaunchId: "startup-child",
        ...override,
      } as NativeCoreLaunch;
      await expect(
        spawnCore("/owned/backend", "profile", "test", 1000, native),
      ).rejects.toMatchObject({ state: "refused" });
      expect(spawn).not.toHaveBeenCalled();
    },
  );
});

describe("explicit fresh launch", () => {
  it("keeps the Codex-read selection without an old drain acknowledgement", async () => {
    const f = fixture();
    const client = await spawnCore("/owned/backend", "profile", "test", 1000, {
      ...f.native,
      startupMode: "fresh",
      hostLifetimeId: "fresh-host",
      childLaunchId: "fresh-child",
      codexRead: { hostId: "codex", trustedTemp: "/fixture/tmp" },
    });
    const args = vi.mocked(spawn).mock.calls[0]![1]!;
    expect(args).toContain("--codex-read-host");
    expect(
      args.slice(
        args.indexOf("--startup-mode"),
        args.indexOf("--startup-mode") + 2,
      ),
    ).toEqual(["--startup-mode", "fresh"]);
    expect(args).not.toContain("--previous-host-drain-confirmed");
    expect(spawn).toHaveBeenCalledTimes(1);
    await client.close();
  });
});

describe("a start that is given up", () => {
  function setup() {
    const f = fixture(false);
    f.handshake.mockReturnValue(new Promise(() => {}));
    const quit = new AbortController();
    const start = spawnCore("/owned/backend", "profile", "test", 30000, {
      ...f.native,
      abandon: quit.signal,
    });
    const end = (code: number | null, signal: NodeJS.Signals | null) => {
      Object.assign(f.child, { exitCode: code, signalCode: signal });
      f.child.emit("close", code, signal);
    };
    return { ...f, quit, start, end };
  }

  it.each([
    ["the signal ended it", null, "SIGTERM", true],
    ["it had left cleanly", 0, null, true],
    ["it had failed by itself", 1, null, false],
    ["it had to be killed", null, "SIGKILL", false],
  ] as const)(
    "ends the starting engine, and tells that %s",
    async (_name, code, signal, clean) => {
      const f = setup();
      const failure = f.start.catch((error: unknown) => error);
      f.quit.abort();
      await vi.waitFor(() => expect(f.child.stdin.writableEnded).toBe(true));
      expect(f.child.kill).toHaveBeenCalledWith("SIGTERM");
      f.end(code, signal);
      await expect(failure).resolves.toMatchObject({
        message: "backend_start_abandoned",
        clean,
      });
    },
  );

  it("ends an engine that still reads at once", async () => {
    vi.useFakeTimers();
    const f = fixture(false);
    f.handshake.mockRestore();
    const quit = new AbortController();
    const moved = vi.fn();
    const failure = spawnCore("/owned/backend", "profile", "test", 15_000, {
      ...f.native,
      abandon: quit.signal,
      onStartReading: moved,
    }).catch((error: unknown) => error);
    const reads = (count: number) =>
      f.child.stderr.emit("data", Buffer.from(`farol-reading ${count}\n`));
    for (const count of [1, 2]) {
      await vi.advanceTimersByTimeAsync(14_000);
      reads(count);
    }
    expect(f.child.kill).not.toHaveBeenCalled();
    quit.abort();
    await vi.advanceTimersByTimeAsync(0);
    expect(f.child.kill).toHaveBeenCalledExactlyOnceWith("SIGTERM");
    // What it still says holds nothing up.
    reads(3);
    expect(moved).toHaveBeenCalledTimes(2);
    Object.assign(f.child, { signalCode: "SIGTERM" });
    f.child.emit("close", null, "SIGTERM");
    await expect(failure).resolves.toEqual(new StartAbandoned(true));
  });

  it("ends an engine that has not taken its Shell metadata", async () => {
    const f = fixture(false);
    // A pipe nobody reads: its write never completes.
    const pipe = new Writable({ write: () => {} });
    Object.assign(f.child, {
      stdio: [f.child.stdin, f.child.stdout, f.child.stderr, pipe],
    });
    const quit = new AbortController();
    const failure = spawnCore("/owned/backend", "profile", "test", 15_000, {
      ...f.native,
      hostLifetimeId: "host-one",
      childLaunchId: "child-one",
      shellMetadata: Buffer.from("synthetic startup metadata"),
      abandon: quit.signal,
    }).catch((error: unknown) => error);
    quit.abort();
    await vi.waitFor(() => expect(f.child.stdin.writableEnded).toBe(true));
    expect(f.child.kill).toHaveBeenCalledExactlyOnceWith("SIGTERM");
    Object.assign(f.child, { signalCode: "SIGTERM" });
    f.child.emit("close", null, "SIGTERM");
    await expect(failure).resolves.toEqual(new StartAbandoned(true));
    expect(f.handshake).not.toHaveBeenCalled();
    expect(pipe.destroyed).toBe(true);
  });

  it("keeps the engine's own failure when it did not end cleanly", async () => {
    const f = fixture(false);
    const quit = new AbortController();
    const refused = new Error("engine refused");
    f.handshake.mockImplementation(() => {
      quit.abort();
      throw refused;
    });
    const start = failure(
      spawnCore("/owned/backend", "profile", "test", 1000, {
        ...f.native,
        abandon: quit.signal,
      }),
    );
    await vi.waitFor(() => expect(f.child.stdin.writableEnded).toBe(true));
    Object.assign(f.child, { exitCode: 1 });
    f.child.emit("close", 1, null);
    expect(await start).toBe(refused);
  });

  it("tells a cleanup that is not confirmed", async () => {
    vi.useFakeTimers();
    const f = setup();
    const start = failure(f.start);
    f.quit.abort();
    await vi.advanceTimersByTimeAsync(6001);
    expect(await start).toMatchObject({
      state: "unknown",
      code: "backend_cleanup_unconfirmed",
    });
  });

  it("spawns nothing once it was given up", async () => {
    const f = fixture();
    vi.mocked(spawn).mockClear();
    await expect(
      spawnCore("/owned/backend", "profile", "test", 1000, {
        ...f.native,
        abandon: AbortSignal.abort(),
      }),
    ).rejects.toMatchObject({ clean: true });
    expect(spawn).not.toHaveBeenCalled();
  });
});
