import { EventEmitter } from "node:events";
import type { ChildProcessWithoutNullStreams } from "node:child_process";
import { PassThrough } from "node:stream";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { Client } from "../../apps/desktop/bridge/client";
import { Decoder, frame } from "../../apps/desktop/bridge/frame";
import type { Request } from "../../apps/desktop/bridge/wire";
import { DesktopGoCore } from "../../apps/desktop/core/host";
import { defaultSettings } from "../../src/apps/desktop/settings/rules";

// The real client and the real core over a scripted child, which answers the
// handshake alone and ends when the test says so. No process runs here.

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

async function lost(release = () => undefined) {
  const child = Object.assign(new EventEmitter(), {
    pid: 123,
    exitCode: null,
    signalCode: null,
    stdin: new PassThrough(),
    stdout: new PassThrough(),
    stderr: new PassThrough(),
    kill: vi.fn(() => true),
  });
  const context = { profileId: "profile", backendGeneration: "backend" };
  const decoder = new Decoder();
  child.stdin.on("data", (bytes: Buffer) =>
    decoder.push(bytes, (value) => {
      const request = value as Request;
      if (request.method !== "core.handshake") return;
      child.stdout.write(
        frame({
          jsonrpc: "2.0",
          id: request.id,
          result: {
            status: "ok",
            requestId: request.id,
            context,
            data: {
              protocolMajor: 1,
              protocolMinor: 0,
              buildId: "build",
              ...context,
              capabilities: [],
              maxFrameBytes: 1048576,
            },
          },
        }),
      );
    }),
  );
  const client = new Client(
    child as unknown as ChildProcessWithoutNullStreams,
    true,
    release,
  );
  await client.handshake(
    {
      protocolMajor: 1,
      protocolMinor: 0,
      buildId: "build",
      profileId: "profile",
    },
    1000,
  );
  const settings = defaultSettings(
    () => "00000000-0000-4000-8000-000000000001",
  );
  const core = new DesktopGoCore(
    client,
    () => settings,
    undefined,
    false,
    undefined,
    false,
    true,
  );
  // It broke the protocol, and its exit is not seen in time.
  child.stdout.write(Buffer.alloc(4));
  await vi.advanceTimersByTimeAsync(6_000);
  return { child, core };
}

it("is released once its exit was seen after all", async () => {
  const { child, core } = await lost();
  // Nothing says yet that the process ended.
  await expect(core.discard()).rejects.toMatchObject({
    code: "backend_cleanup_unconfirmed",
  });
  child.emit("close", null, "SIGKILL");
  await vi.advanceTimersByTimeAsync(0);
  await expect(core.discard()).resolves.toBeUndefined();
  // For Quit it stays an end that was not confirmed.
  await expect(core.close()).rejects.toMatchObject({
    code: "backend_cleanup_unconfirmed",
  });
});

it("is not released while what its launch held is not let go", async () => {
  const { child, core } = await lost(() => {
    throw new Error("the profile is still held");
  });
  child.emit("close", null, "SIGKILL");
  await vi.advanceTimersByTimeAsync(0);
  await expect(core.discard()).rejects.toMatchObject({
    code: "backend_cleanup_unconfirmed",
  });
});
