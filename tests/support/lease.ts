import { spawn } from "node:child_process";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";

import type { PromotionLeaseGuard } from "../../src/apps/desktop/live-task-registry";
import {
  acquirePromotionLease,
  promotionLeasePath,
  releasePromotionLease,
  verifyPromotionLease,
} from "../../apps/desktop/update/lease";

const childScript = fileURLToPath(
  new URL("../integration/fixtures/promotion-lease-child.mjs", import.meta.url),
);

const roots: string[] = [];
const children: ReturnType<typeof spawn>[] = [];

/** Kills every holder process and removes every root this file handed out. */
export async function releaseLeaseFixtures(): Promise<void> {
  await Promise.all(children.splice(0).map((child) => killAndWait(child)));
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
}

export async function userData(): Promise<string> {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-lease-fence-"));
  roots.push(root);
  return root;
}

function waitForLine(
  child: ReturnType<typeof spawn>,
  needle: string,
): Promise<void> {
  return new Promise((resolve, reject) => {
    let buffer = "";
    const onData = (chunk: Buffer) => {
      buffer += chunk.toString("utf8");
      if (buffer.includes(needle)) {
        child.stdout?.off("data", onData);
        resolve();
      }
    };
    child.stdout?.on("data", onData);
    child.once("error", reject);
    setTimeout(
      () => reject(new Error(`timed out waiting for ${needle}`)),
      10_000,
    ).unref();
  });
}

function killAndWait(child: ReturnType<typeof spawn>): Promise<void> {
  return new Promise((resolve) => {
    if (child.exitCode !== null || child.signalCode !== null) {
      resolve();
      return;
    }
    child.once("close", () => resolve());
    child.kill("SIGKILL");
  });
}

/**
 * The adversary: removes the lease file this hold locks and lets a real
 * second process take its replacement. After this returns, the hold's own
 * inode is unreachable by name and another live holder exists.
 */
export async function stealLease(root: string): Promise<void> {
  await fs.unlink(promotionLeasePath(root));
  const holder = spawn(
    process.execPath,
    [childScript, root, "hold", "adversary-generation"],
    { stdio: ["ignore", "pipe", "pipe"] },
  );
  children.push(holder);
  await waitForLine(holder, "ACQUIRED");
}

/**
 * A real `admission` lease, plus a one-shot sabotage fired in the gap
 * between the entry check and the next fence. `verify` itself is the real
 * `verifyPromotionLease`; nothing about the check is faked.
 */
export function racingLeaseGuard(
  root: string,
  sabotage: (() => Promise<void>) | null,
): PromotionLeaseGuard & { verifies: () => number } {
  let verifies = 0;
  return {
    verifies: () => verifies,
    acquireForAdmission: async () => {
      const handle = await acquirePromotionLease(root, "app-gen", "admission");
      if (!handle) return null;
      return {
        release: () => releasePromotionLease(handle),
        verify: async () => {
          const held = await verifyPromotionLease(handle);
          verifies += 1;
          if (verifies === 1 && sabotage) await sabotage();
          return held;
        },
      };
    },
  };
}

/**
 * A real second process holding the lease before the call under test
 * begins: the ordinary "a promotion is live right now" case, as opposed to
 * a lease stolen mid-phase.
 */
export async function holdLeaseInAnotherProcess(root: string): Promise<void> {
  const holder = spawn(
    process.execPath,
    [childScript, root, "hold", "promotion-generation"],
    { stdio: ["ignore", "pipe", "pipe"] },
  );
  children.push(holder);
  await waitForLine(holder, "ACQUIRED");
}
