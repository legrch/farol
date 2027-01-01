import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { Client } from "../../apps/desktop/engine/bridge/client";
import { TaskRegistryBridge } from "../../apps/desktop/engine/bridge/chat/registry";
import { startContextCore } from "../../tooling/context-core";
import { CONTEXT_CORE_MS, startContextOwner } from "../support/context";
import { goCoreExecutable } from "../support/rules";
import { profileParent } from "../support/settings";

// A launch over the context store and the execution fence that an earlier
// version left: a real core over a private store, the desktop's real bridge and
// codec, and the fence Go keeps under that store.

vi.setConfig({ testTimeout: CONTEXT_CORE_MS });

// The task whose context the core's fixture lays.
const thread = "0199c0de-0000-7000-8000-00000000f101";
const left = { taskId: thread, turnId: "turn-left" };

const roots: string[] = [];
const cores: Client[] = [];
afterEach(async () => {
  await Promise.all(
    cores.splice(0).map((core) => core.close().catch(() => undefined)),
  );
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function privateRoot(parent = os.tmpdir()): Promise<string> {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(parent, "farol-context-owner-")),
  );
  roots.push(root);
  const core = path.join(root, "core");
  await fs.mkdir(core, { mode: 0o700 });
  return core;
}

async function started(...given: Parameters<typeof startContextOwner>) {
  const core = await startContextOwner(...given);
  cores.push(core);
  return core;
}

const FENCE = "secure-mcp-connector/computer-authority/execution-fence";
const STORE = "context-continuity";

async function fenced(root: string): Promise<number> {
  const names = await fs
    .readdir(path.join(root, "state", FENCE))
    .catch(() => [] as string[]);
  return names.filter((name) => name.endsWith(".json")).length;
}

// The earlier run: a summary was sent and its fence is up when the core ends.
async function summaryLeft(root: string): Promise<void> {
  await (await started(root, "sent")).close();
  expect(await fenced(root)).toBe(1);
}

// The state an earlier build keeps: the context store and the raised fences.
async function kept(core: string): Promise<Record<string, string>> {
  const state = path.join(core, "state");
  const files: Record<string, string> = {};
  for (const root of [STORE, FENCE]) {
    const entries = await fs
      .readdir(path.join(state, root), { recursive: true, withFileTypes: true })
      .catch(() => []);
    for (const entry of entries) {
      if (!entry.isFile()) continue;
      const file = path.join(entry.parentPath, entry.name);
      files[path.relative(state, file)] = await fs.readFile(file, "utf8");
    }
  }
  return files;
}

// A launch of the desktop over the core an earlier run left, as far as it goes
// for the context.
async function launch(root: string) {
  const core = await started(root);
  const tasks = new TaskRegistryBridge(core);
  await expect(tasks.open()).resolves.toMatchObject({ status: "done" });
  await expect(tasks.recover()).resolves.toMatchObject({ status: "done" });
  return { core, tasks };
}

// What a Computer read answers a member of that core.
async function read(core: Client) {
  await core.request("computer.member.join", { digest: "a".repeat(64) });
  return core.request("computer.workspace.read", {});
}

const fencedRead = {
  status: "refused",
  code: "COMPUTER_SUMMARY_PHASE_ACTIVE",
};

describe("a launch over the context an earlier version left", () => {
  // Without its record in the store no summary can owe what the fence holds.
  it.each([
    ["keeps the fence of a summary that may have left", true, 1],
    ["lowers a fence that no summary owes", false, 0],
  ] as const)("%s", async (_name, owed, fences) => {
    const root = await privateRoot();
    await summaryLeft(root);
    if (!owed) {
      await fs.rm(path.join(root, "state", STORE), { recursive: true });
    }

    const { core } = await launch(root);
    const answer = expect(await read(core));
    if (fences === 0) answer.not.toMatchObject(fencedRead);
    else answer.toMatchObject(fencedRead);
    await core.close();
    expect(await fenced(root)).toBe(fences);
  });

  it("leaves a store without a fence as it is, until its task is closed", async () => {
    const root = await privateRoot();
    await (await started(root, "settled")).close();
    expect(await fenced(root)).toBe(0);
    const before = await kept(root);
    expect(Object.keys(before).length).toBeGreaterThan(0);

    const { core, tasks } = await launch(root);
    expect(await kept(root)).toEqual(before);
    // Its task is in the registry, so nothing of it goes yet.
    await expect(tasks.deleteContext(thread)).resolves.toBe("failed");
    await expect(tasks.close(left)).resolves.toMatchObject({ status: "done" });
    await expect(tasks.deleteContext(thread)).resolves.toBe("deleted");
    await core.close();
    expect(await kept(root)).not.toEqual(before);
  });
});

it("starts the product's engine over the same state again", async () => {
  const root = await privateRoot(profileParent());
  const seen: string[] = [];
  for (let start = 0; start < 2; start++) {
    const core = await startContextCore(goCoreExecutable(), root);
    cores.push(core);
    seen.push(core.verifiedContext.profileId);
    await core.close();
  }
  expect(new Set(seen).size).toBe(2);
});
