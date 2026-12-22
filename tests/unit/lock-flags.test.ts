// What each lock holder asks of the macOS kernel: one `open(2)` carrying the
// BSD lock flag. The open call is intercepted after it is recorded, so this
// holds on any host and proves only the call, never an exclusion.
import { constants } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const probe = vi.hoisted(() => ({ calls: [] as unknown[][] }));

vi.mock("node:fs", async (original) => {
  const actual = await original<typeof import("node:fs")>();
  return {
    ...actual,
    openSync: (...args: unknown[]) => {
      probe.calls.push(args);
      throw Object.assign(new Error("fixture"), { code: "ENOENT" });
    },
  };
});

// The shipped macOS lock on every host, also where tests substitute it.
vi.mock(
  "../../src/pkg/lock/open.ts",
  () => import("../../src/pkg/lock/darwin.ts"),
);

import {
  acquirePromotionLease,
  isPromotionLeaseHeldSync,
} from "../../apps/desktop/update/lease";
import { PrivateExecutionFence } from "../../src/modules/computer/infra/mcp/fence";
import { PrivateMcpLifecycle } from "../../src/modules/computer/infra/mcp/lifecycle";
// @ts-expect-error Tooling deliberately runs as plain JavaScript.
import * as tooling from "../../tooling/promotion-lease.mjs";

const platform = Object.getOwnPropertyDescriptor(process, "platform")!;
const cloexec =
  (constants as typeof constants & { O_CLOEXEC?: number }).O_CLOEXEC ?? 0;
const guarded = constants.O_NOFOLLOW | cloexec | constants.O_NONBLOCK;
const SHARED = 0x10;
const EXCLUSIVE = 0x20;
const acquire = constants.O_RDWR | constants.O_CREAT | guarded;
const inspect = constants.O_RDONLY | guarded;

let root: string;
beforeEach(async () => {
  root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-lock-flags-")),
  );
  Object.defineProperty(process, "platform", {
    ...platform,
    value: "darwin",
  });
  probe.calls.length = 0;
  const real = fs.open.bind(fs);
  vi.spyOn(fs, "open").mockImplementation(async (file, flags, mode) => {
    if (!String(file).endsWith(".lock") && !String(file).endsWith(".lease"))
      return real(file, flags, mode);
    probe.calls.push([file, flags, mode]);
    throw Object.assign(new Error("fixture"), { code: "EIO" });
  });
});
afterEach(async () => {
  Object.defineProperty(process, "platform", platform);
  vi.restoreAllMocks();
  await fs.rm(root, { recursive: true, force: true });
});

const only = () => {
  expect(probe.calls).toHaveLength(1);
  const [file, flags, mode] = probe.calls[0]!;
  return { file: path.relative(root, String(file)), flags, mode };
};

describe.each([
  ["desktop", acquirePromotionLease],
  ["tooling", tooling.acquirePromotionLease as typeof acquirePromotionLease],
] as const)("%s promotion lease", (_name, take) => {
  it("takes one exclusive lock in the open call itself", async () => {
    await expect(take(root, "gen", "promotion")).rejects.toThrow("fixture");
    expect(only()).toEqual({
      file: path.join("farol-state", "promotion.lease"),
      flags: acquire | EXCLUSIVE,
      mode: 0o600,
    });
  });
});

describe("promotion lease probes", () => {
  it("asks the desktop side for a shared lock without creating the file", () => {
    expect(isPromotionLeaseHeldSync(root)).toBe(false);
    expect(only()).toEqual({
      file: path.join("farol-state", "promotion.lease"),
      flags: inspect | SHARED,
      mode: undefined,
    });
  });

  it("asks the tooling side for a shared lock without creating the file", async () => {
    await expect(tooling.isPromotionLeaseHeld(root)).resolves.toBe(true);
    expect(only()).toEqual({
      file: path.join("farol-state", "promotion.lease"),
      flags: inspect | SHARED,
      mode: undefined,
    });
  });
});

describe("Computer locks", () => {
  it("takes the execution fence shared for one Computer effect", async () => {
    const fence = new PrivateExecutionFence({ root });
    await expect(fence.acquireAdmission()).resolves.toEqual({
      admitted: false,
      code: "COMPUTER_EXECUTION_FENCE_UNREADABLE",
    });
    expect(only()).toEqual({
      file: path.join("execution-fence", "admission.lock"),
      flags: acquire | SHARED,
      mode: 0o600,
    });
  });

  it("takes the execution fence exclusive to raise a phase", async () => {
    const fence = new PrivateExecutionFence({ root });
    await expect(
      fence.raise({ operationId: "op", taskId: "task" }),
    ).rejects.toThrow("fixture");
    expect(only()).toEqual({
      file: path.join("execution-fence", "admission.lock"),
      flags: acquire | EXCLUSIVE,
      mode: 0o600,
    });
  });

  it.each([
    [
      "shared",
      SHARED,
      (life: PrivateMcpLifecycle) => life.join("a".repeat(64)),
    ],
    [
      "exclusive",
      EXCLUSIVE,
      (life: PrivateMcpLifecycle) => life.prepare("a".repeat(64)),
    ],
  ] as const)(
    "takes the MCP lifetime %s in the open call itself",
    async (_name, lock, use) => {
      await expect(use(new PrivateMcpLifecycle(root))).rejects.toThrow(
        "COMPUTER_MCP_LIFECYCLE_UNVERIFIED",
      );
      expect(only()).toEqual({
        file: path.join("mcp-lifecycle", "lifetime.lock"),
        flags: acquire | lock,
        mode: 0o600,
      });
    },
  );
});
