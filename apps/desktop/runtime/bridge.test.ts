import { createServer } from "node:net";
import {
  lstat,
  mkdir,
  mkdtemp,
  realpath,
  rm,
  stat,
  writeFile,
} from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { CodexCallerRelayRuntime } from "../../../src/apps/desktop/codex-caller-relay";
import { createBridge, type BridgePorts } from "./bridge";

// The relay start over a scripted launcher. The state directories are real
// private temporary directories, so the socket cleanup runs on a real file
// system. No socket server of the product runs.
function fake<T>(value: unknown): T {
  return value as T;
}

const roots: string[] = [];
afterEach(async () => {
  while (roots.length > 0) {
    const root = roots.pop();
    if (root) await rm(root, { recursive: true, force: true });
  }
});

async function privateTemp(base: string = os.tmpdir()): Promise<string> {
  const root = await realpath(await mkdtemp(path.join(base, "bridge-")));
  roots.push(root);
  return root;
}

function build(
  options: Readonly<{
    root: string;
    e2eHome?: string;
    relayStart?: () => Promise<unknown>;
  }>,
) {
  const events: string[] = [];
  const relayHandle = { close: vi.fn(async () => {}), id: "relay" };
  const relayStarts: unknown[] = [];
  const ports: BridgePorts = {
    statePaths: () => ({ callerRelay: path.join(options.root, "relay") }),
    isolatedE2EHome: options.e2eHome,
    startCodexCallerRelay: async (startOptions) => {
      relayStarts.push(startOptions);
      events.push("relay-start");
      return fake<CodexCallerRelayRuntime>(
        (await options.relayStart?.()) ?? relayHandle,
      );
    },
  };
  return { bridge: createBridge(ports), events, relayHandle, relayStarts };
}

describe("caller relay", () => {
  it("starts the relay under the profile directory and keeps it in the owner cell", async () => {
    const root = await privateTemp();
    const h = build({ root });
    expect(h.bridge.relay.get()).toBeNull();
    await h.bridge.initializeCallerRelay();
    expect(h.relayStarts).toEqual([{ root: path.join(root, "relay") }]);
    expect(h.bridge.relay.get()).toBe(h.relayHandle);
  });

  it("starts nothing when a relay is already held", async () => {
    const root = await privateTemp();
    const h = build({ root });
    await h.bridge.initializeCallerRelay();
    await h.bridge.initializeCallerRelay();
    expect(h.relayStarts).toHaveLength(1);
  });

  it("starts nothing when main already put a relay in the cell", async () => {
    const root = await privateTemp();
    const h = build({ root });
    const mine = fake<CodexCallerRelayRuntime>({ id: "main" });
    h.bridge.relay.set(mine);
    await h.bridge.initializeCallerRelay();
    expect(h.relayStarts).toHaveLength(0);
    expect(h.bridge.relay.get()).toBe(mine);
  });

  it("swallows a failed start and leaves the cell empty", async () => {
    const root = await privateTemp();
    const h = build({
      root,
      relayStart: async () => {
        throw new Error("RELAY_FAILED");
      },
    });
    await expect(h.bridge.initializeCallerRelay()).resolves.toBeUndefined();
    expect(h.bridge.relay.get()).toBeNull();
    expect(h.relayStarts).toHaveLength(1);
  });

  it("clears a handle from an earlier run when a later start fails", async () => {
    const root = await privateTemp();
    let fail = false;
    const h = build({
      root,
      relayStart: async () => {
        if (fail) throw new Error("RELAY_FAILED");
        return { id: "first" };
      },
    });
    await h.bridge.initializeCallerRelay();
    h.bridge.relay.set(null);
    fail = true;
    await h.bridge.initializeCallerRelay();
    expect(h.bridge.relay.get()).toBeNull();
  });

  it("removes a socket of this user before it starts", async () => {
    // A unix socket path must stay short, so the profile directory is not used.
    const short = await privateTemp("/tmp");
    const relayRoot = path.join(short, "relay");
    await mkdir(relayRoot);
    const socket = path.join(relayRoot, "caller-relay.sock");
    const server = createServer();
    await new Promise<void>((resolve) => server.listen(socket, resolve));
    try {
      expect((await lstat(socket)).isSocket()).toBe(true);
      const h = build({ root: short });
      await h.bridge.initializeCallerRelay();
      await expect(lstat(socket)).rejects.toThrow();
      expect(h.relayStarts).toHaveLength(1);
    } finally {
      await new Promise<void>((resolve) => server.close(() => resolve()));
    }
  });

  it("leaves a regular file named like the socket alone", async () => {
    const root = await privateTemp();
    await mkdir(path.join(root, "relay"));
    const file = path.join(root, "relay", "caller-relay.sock");
    await writeFile(file, "not a socket");
    const h = build({ root });
    await h.bridge.initializeCallerRelay();
    expect((await stat(file)).isFile()).toBe(true);
    expect(h.relayStarts).toHaveLength(1);
  });

  it("starts when there is no previous socket", async () => {
    const root = await privateTemp();
    const h = build({ root });
    await h.bridge.initializeCallerRelay();
    expect(h.events).toEqual(["relay-start"]);
  });

  it("asks for the directory witness only under an isolated E2E home", async () => {
    const root = await privateTemp();
    const plain = build({ root });
    await plain.bridge.initializeCallerRelay();
    expect(plain.relayStarts[0]).not.toHaveProperty("onDirectoryPrepared");

    const e2e = build({ root, e2eHome: "/e2e/home" });
    await e2e.bridge.initializeCallerRelay();
    const given = e2e.relayStarts[0] as {
      root: string;
      onDirectoryPrepared: (witness: unknown) => void;
    };
    expect(typeof given.onDirectoryPrepared).toBe("function");
    expect(e2e.bridge.directoryWitness.get()).toBeNull();
    const witness = { created: true };
    given.onDirectoryPrepared(witness);
    expect(e2e.bridge.directoryWitness.get()).toBe(witness);
    expect(plain.bridge.directoryWitness.get()).toBeNull();
  });
});

describe("owner cells", () => {
  it("starts a replacement after main clears the cell, as Quit does", async () => {
    const root = await privateTemp();
    const h = build({ root });
    await h.bridge.initializeCallerRelay();
    h.bridge.relay.set(null);
    await h.bridge.initializeCallerRelay();
    expect(h.relayStarts).toHaveLength(2);
  });

  it("does not close a handle by itself", async () => {
    const root = await privateTemp();
    const h = build({ root });
    await h.bridge.initializeCallerRelay();
    h.bridge.relay.set(null);
    expect(h.relayHandle.close).not.toHaveBeenCalled();
  });
});
