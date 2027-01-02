import { execFile } from "node:child_process";
import fs from "node:fs/promises";
import path from "node:path";
import { promisify } from "node:util";
import { afterEach, expect, it } from "vitest";

import { ProductSettingsStore } from "../support/settings";
import { RuledConfigurationService as ProductConfigurationService } from "../support/rules";
import { taskPolicy, fixtureTaskModelPolicy } from "../fixtures/task-policy";
import { profileParent } from "../support/settings";

const execute = promisify(execFile);
const roots: string[] = [];
const now = Date.parse("2026-09-29T22:00:00.000Z");
const verifiedAt = new Date(now).toISOString();

afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function repository() {
  const base = await fs.realpath(
    await fs.mkdtemp(path.join(profileParent(), "farol-primary-task-")),
  );
  roots.push(base);
  const root = path.join(base, "project");
  await fs.mkdir(path.join(base, "home"));
  await execute("/usr/bin/git", ["init", root], {
    env: {
      HOME: path.join(base, "home"),
      PATH: "/usr/bin:/bin",
      GIT_CONFIG_GLOBAL: "/dev/null",
      GIT_CONFIG_NOSYSTEM: "1",
    },
    timeout: 3_000,
    maxBuffer: 4_096,
  });
  const stat = await fs.lstat(root, { bigint: true });
  return {
    base,
    root,
    rootIdentity: { device: String(stat.dev), inode: String(stat.ino) },
  };
}

it("carries an explicitly approved primary checkout from folder verification to the saved task route", async () => {
  const { base, root, rootIdentity } = await repository();
  const store = new ProductSettingsStore({ root: path.join(base, "state") });
  const seed = new ProductConfigurationService(store, {
    now: () => verifiedAt,
  });
  await seed.initialize();
  const initial = seed.snapshot();
  if (initial.status !== "ready")
    throw new Error("fixture settings unavailable");
  const workspaceId = "00000000-0000-4000-8000-000000000002";
  // Host fields are fixture evidence only; this test never connects or runs a model.
  await seed.seed({
    ...initial.settings,
    revision: initial.settings.revision + 1,
    tasks: taskPolicy(),
    computer: {
      ...initial.settings.computer,
      workspaces: [
        {
          workspaceId,
          root,
          label: "Primary",
          access: "read",
          excludedPaths: [],
          rootIdentity,
          gitHistoryApproved: true,
        },
      ],
    },
    nativeHosts: {
      generation: 2,
      codex: {
        executablePath: "/fixture/codex",
        executableSha256: "a".repeat(64),
        version: "0.159.0",
        protocol: "codex-app-server/v2",
        schemaSha256: "b".repeat(64),
        verifiedAt,
        localVerification: {
          executableSha256: "a".repeat(64),
          schemaSha256: "b".repeat(64),
          buildId: "c".repeat(64),
          verifiedAt,
        },
        liveVerification: null,
        agentVerification: null,
      },
      taskRoute: null,
    },
  });
  const service = new ProductConfigurationService(store, {
    now: () => verifiedAt,
    taskModelPolicy: fixtureTaskModelPolicy,
  });
  await service.initialize();
  // What Go's discovery answers for this checkout once history is approved.
  const metadata = {
    gitDirectory: path.join(root, ".git"),
    commonDirectory: path.join(root, ".git"),
  };
  const verified = await service.recordComputerVerification(
    workspaceId,
    {
      profile: "computer.local.read/1",
      runtimeGeneration: "fixture",
      buildId: "c".repeat(64),
      protocol: "readonly-workspace/1",
    },
    { rootIdentity, gitMetadata: metadata },
  );
  if (verified.snapshot.status !== "ready")
    throw new Error("fixture verification unavailable");
  expect(
    verified.snapshot.settings.computer.workspaces[0]?.gitHistoryApproved,
  ).toBe(true);
  const selection = {
    transport: "codex-shared-proxy/v1",
    socketPath: "/fixture/codex.sock",
    expectedCodexHome: "/fixture/codex-home",
    workspaceId,
    projectId: "00000000-0000-4000-8000-000000000003",
    projectRoot: root,
    projectIdentity: rootIdentity,
    gitCommonDirectory: path.join(root, ".git"),
    execution: { sandbox: "read-only", approvalPolicy: "on-request" },
    harness: "codex",
    computerGeneration: verified.snapshot.settings.computer.generation,
    hostGeneration: 2,
    approvedAt: verifiedAt,
    expiresAt: now + 60_000,
  };
  const saved = verified.snapshot.settings;
  await service.seed({
    ...saved,
    nativeHosts: { ...saved.nativeHosts, taskRoute: selection },
  });
  const loaded = service.snapshot();
  if (loaded.status !== "ready") throw new Error("fixture route unavailable");
  const route = loaded.settings.nativeHosts.taskRoute;
  expect(route?.gitCommonDirectory).toBe(path.join(root, ".git"));
  const invalidated = await service.recordComputerVerification(
    workspaceId,
    {
      profile: "computer.local.read/1",
      runtimeGeneration: "fixture",
      buildId: "c".repeat(64),
      protocol: "readonly-workspace/1",
    },
    { rootIdentity, gitMetadata: null },
  );
  expect(invalidated).toMatchObject({
    ok: true,
    snapshot: {
      settings: { computer: { workspaces: [{ gitHistoryApproved: false }] } },
    },
  });
});
