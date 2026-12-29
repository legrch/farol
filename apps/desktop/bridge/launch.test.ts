import { homedir } from "node:os";
import { PassThrough } from "node:stream";
import { describe, expect, it, vi } from "vitest";
import { BridgeError } from "./errors.ts";
import {
  copyNativeCodexReadLaunch,
  copyShellMetadata,
  nativeArguments,
  refuseInvalidNative,
  refuseInvalidStartup,
  startupArguments,
  writeShellMetadata,
  type NativeCoreLaunch,
} from "./launch.ts";

function launch(fields: Partial<NativeCoreLaunch> = {}): NativeCoreLaunch {
  return {
    stateDirectory: "/private/state",
    home: "/home",
    ownerId: "owner-1",
    computerId: "computer-1",
    ...fields,
  };
}

function refusal(action: () => void): string | undefined {
  try {
    action();
  } catch (error) {
    if (error instanceof BridgeError) return `${error.state}:${error.code}`;
    throw error;
  }
  return undefined;
}

describe("copyNativeCodexReadLaunch", () => {
  it("returns nothing when the field is absent or undefined", () => {
    expect(copyNativeCodexReadLaunch({})).toBeUndefined();
    expect(copyNativeCodexReadLaunch({ codexRead: undefined })).toBeUndefined();
  });

  it("copies exactly the two trusted fields into a frozen value", () => {
    const copied = copyNativeCodexReadLaunch({
      codexRead: { hostId: "codex", trustedTemp: "/tmp/codex" },
    });
    expect(copied).toEqual({ hostId: "codex", trustedTemp: "/tmp/codex" });
    expect(Object.isFrozen(copied)).toBe(true);
  });

  it("refuses accessors, inherited fields and any other shape", () => {
    const refused = "refused:invalid_codex_read_launch";
    const getter = {};
    Object.defineProperty(getter, "codexRead", { get: () => undefined });
    expect(refusal(() => copyNativeCodexReadLaunch(getter))).toBe(refused);
    expect(
      refusal(() =>
        copyNativeCodexReadLaunch(Object.create({ codexRead: {} })),
      ),
    ).toBe(refused);
    for (const codexRead of [
      null,
      "codex",
      { hostId: "codex" },
      { hostId: "other", trustedTemp: "/tmp" },
      { hostId: "codex", trustedTemp: 1 },
      { hostId: "codex", trustedTemp: "/tmp", extra: true },
    ])
      expect(refusal(() => copyNativeCodexReadLaunch({ codexRead }))).toBe(
        refused,
      );
  });
});

describe("refuseInvalidStartup", () => {
  it("accepts no launch, normal and a complete fresh recovery", () => {
    expect(refusal(() => refuseInvalidStartup(undefined))).toBeUndefined();
    expect(
      refusal(() => refuseInvalidStartup(launch({ startupMode: "normal" }))),
    ).toBeUndefined();
    expect(
      refusal(() =>
        refuseInvalidStartup(
          launch({
            startupMode: "fresh",
            hostLifetimeId: "host",
            childLaunchId: "child",
            previousHostDrainConfirmed: false,
          }),
        ),
      ),
    ).toBeUndefined();
  });

  it("refuses an unknown startup mode", () => {
    expect(
      refusal(() =>
        refuseInvalidStartup(
          launch({ startupMode: "other" as unknown as "normal" }),
        ),
      ),
    ).toBe("refused:invalid_native_launch");
  });

  it("refuses a fresh launch without identity or with a confirmed drain", () => {
    const code = "refused:invalid_recovery_launch";
    expect(
      refusal(() => refuseInvalidStartup(launch({ startupMode: "fresh" }))),
    ).toBe(code);
    expect(
      refusal(() =>
        refuseInvalidStartup(
          launch({
            startupMode: "fresh",
            hostLifetimeId: "host",
            childLaunchId: "child",
            previousHostDrainConfirmed: true,
          }),
        ),
      ),
    ).toBe(code);
  });
});

describe("refuseInvalidNative", () => {
  const code = "refused:invalid_native_launch";

  it("accepts safe identifiers", () => {
    expect(
      refusal(() =>
        refuseInvalidNative(
          launch({
            hostLifetimeId: "host",
            childLaunchId: "child",
          }),
        ),
      ),
    ).toBeUndefined();
  });

  it("refuses unsafe identifiers, a half pair and a bad path", () => {
    for (const fields of [
      { ownerId: "-bad" },
      { computerId: "" },
      { computerId: null as unknown as string },
      { hostLifetimeId: "host" },
      { childLaunchId: "child" },
      { hostLifetimeId: "host", childLaunchId: "/bad" },
      { stateDirectory: "state" },
      { home: undefined as unknown as string },
    ])
      expect(refusal(() => refuseInvalidNative(launch(fields)))).toBe(code);
  });
});

describe("nativeArguments and startupArguments", () => {
  it("names the state directory and native identity in order", () => {
    expect(nativeArguments(launch())).toEqual([
      "--state-directory",
      "/private/state",
      "--owner",
      "owner-1",
      "--computer",
      "computer-1",
      "--home",
      "/home",
    ]);
    expect(
      nativeArguments(
        launch({ hostLifetimeId: "host", childLaunchId: "child" }),
      ).slice(-4),
    ).toEqual(["--host-lifetime", "host", "--child-launch", "child"]);
  });

  it("leaves the whole computer pair out where none is named", () => {
    const native = launch({ computerId: undefined });
    expect(refusal(() => refuseInvalidNative(native))).toBeUndefined();
    expect(nativeArguments(native)).toEqual([
      "--state-directory",
      "/private/state",
      "--owner",
      "owner-1",
      "--home",
      "/home",
    ]);
  });

  it("adds optional flags only when they were requested", () => {
    expect(startupArguments(undefined, undefined)).toEqual([]);
    expect(startupArguments(launch(), undefined)).toEqual([]);
    expect(
      startupArguments(
        launch({
          startupMode: "fresh",
          previousHostDrainConfirmed: true,
        }),
        { hostId: "codex", trustedTemp: "/tmp/codex" },
      ),
    ).toEqual([
      "--startup-mode",
      "fresh",
      "--previous-host-drain-confirmed",
      "--codex-read-host",
      "codex",
      "--codex-read-temp",
      "/tmp/codex",
    ]);
  });
});

describe("copyShellMetadata", () => {
  const ready = {
    hostLifetimeId: "host",
    childLaunchId: "child",
  };

  it("has nothing to copy without metadata", () => {
    expect(copyShellMetadata(undefined)).toBeUndefined();
    expect(copyShellMetadata(launch())).toBeUndefined();
  });

  it("copies the bytes so later caller changes do not reach the child", () => {
    const source = new Uint8Array([1, 2, 3]);
    const copied = copyShellMetadata(
      launch({ ...ready, shellMetadata: source }),
    );
    source[0] = 9;
    expect([...(copied ?? [])]).toEqual([1, 2, 3]);
  });

  it("refuses empty, oversized, non-byte or unauthorised metadata", () => {
    const code = "refused:invalid_shell_launch_metadata";
    for (const fields of [
      { ...ready, shellMetadata: new Uint8Array() },
      { ...ready, shellMetadata: new Uint8Array(256 * 1024 + 1) },
      { ...ready, shellMetadata: "bytes" as unknown as Uint8Array },
      { shellMetadata: new Uint8Array(1) },
    ])
      expect(refusal(() => copyShellMetadata(launch(fields)))).toBe(code);
  });
});

describe("writeShellMetadata", () => {
  it("settles once the bytes are delivered", async () => {
    const stream = new PassThrough();
    const chunks: Buffer[] = [];
    stream.on("data", (chunk: Buffer) => chunks.push(chunk));
    await writeShellMetadata(stream, Buffer.from("meta"), 1000);
    expect(Buffer.concat(chunks).toString()).toBe("meta");
  });

  it("reports an unavailable delivery when the pipe fails", async () => {
    const stream = new PassThrough();
    const failing = writeShellMetadata(stream, Buffer.from("meta"), 1000);
    stream.destroy(new Error("broken"));
    await expect(failing).rejects.toMatchObject({
      state: "unavailable",
      code: "shell_metadata_delivery_failed",
    });
  });

  it("reports an unavailable delivery when the budget expires", async () => {
    const stalled = new PassThrough({ highWaterMark: 1 });
    stalled.pause();
    await expect(
      writeShellMetadata(stalled, Buffer.alloc(1 << 20), 20),
    ).rejects.toMatchObject({
      state: "unavailable",
      code: "shell_metadata_delivery_failed",
    });
  });
});

describe("model launch facts", () => {
  it("uses the supplied home alone when both home readers agree", () => {
    expect(
      nativeArguments(launch({ buildEnvironment: "preview", home: homedir() })),
    ).not.toContain("--account-home");
  });
  it.each(["dev", "owner-preview", "preview"] as const)(
    "keeps native home for %s",
    (buildEnvironment) => {
      const given = launch({ buildEnvironment, home: "/isolated" });
      const args = nativeArguments(given);
      expect(args[args.indexOf("--home") + 1]).toBe("/isolated");
      expect(args[args.indexOf("--build-environment") + 1]).toBe(
        buildEnvironment,
      );
      if (buildEnvironment === "preview" && homedir() !== given.home)
        expect(args[args.indexOf("--account-home") + 1]).toBe(homedir());
      else expect(args).not.toContain("--account-home");
    },
  );
  it.each([
    ["0", "/fixture", false],
    ["1", "relative", false],
    ["1", "", false],
    ["1", "/fixture", true],
  ] as const)("gates the test override (%s, %s)", (e2e, path, enabled) => {
    try {
      vi.stubEnv("FAROL_E2E", e2e);
      vi.stubEnv("FAROL_MODEL_E2E_CODEX_CONFIG_PATH", path);
      const args = nativeArguments(launch({ buildEnvironment: "dev" }));
      expect(args.includes("--codex-config")).toBe(enabled);
      if (enabled) expect(args[args.indexOf("--codex-config") + 1]).toBe(path);
      expect(nativeArguments(launch())).not.toContain("--codex-config");
    } finally {
      vi.unstubAllEnvs();
    }
  });
});
