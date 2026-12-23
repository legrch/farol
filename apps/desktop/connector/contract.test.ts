import { describe, expect, it } from "vitest";

import { selectedCodexTaskRouteLaunch } from "./contract";
import { ProductSettingsSchema } from "../../../src/pkg/product-settings/contract";
import {
  taskGrantPolicy,
  taskPolicy,
} from "../../../tests/fixtures/task-policy";

function settings() {
  return ProductSettingsSchema.parse({
    schema: 1,
    revision: 9,
    general: {
      openAtLaunch: "browser",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: "00000000-0000-4000-8000-000000000001",
      generation: 7,
      name: "Owner Mac",
      commands: "verification",
      workspaces: [
        {
          workspaceId: "00000000-0000-4000-8000-000000000002",
          root: "/Users/example/read",
          label: "Read",
          access: "read",
          excludedPaths: ["/Users/example/read/private"],
          rootIdentity: { device: "5", inode: "98" },
        },
        {
          workspaceId: "00000000-0000-4000-8000-000000000003",
          root: "/Users/example/write",
          label: "Write",
          access: "write",
          excludedPaths: [],
          rootIdentity: { device: "5", inode: "97" },
        },
      ],
    },
    setup: {
      chatgpt: readiness(),
      computer: readiness(),
      connect: readiness(),
      hosts: readiness(),
      verify: readiness(),
    },
  });
}

function readiness() {
  return {
    visited: false,
    skipped: false,
    configured: false,
    reachable: "unknown" as const,
    verified: null,
    needsAction: "Pending.",
    unavailable: null,
    outcomeUnknown: false,
  };
}

describe("owner-selected Codex task route", () => {
  it("selects the task route only from the current owner approval", () => {
    const base = settings();
    const selected = ProductSettingsSchema.parse({
      ...base,
      nativeHosts: {
        generation: 2,
        codex: {
          executablePath: "/Users/example/bin/codex",
          executableSha256: "a".repeat(64),
          version: "0.153.4",
          protocol: "codex-app-server/v2",
          schemaSha256: "b".repeat(64),
          verifiedAt: new Date(1_789_516_700_000).toISOString(),
        },
      },
      computer: {
        ...base.computer,
        workspaces: base.computer.workspaces.map((workspace) =>
          workspace.access === "write"
            ? {
                ...workspace,
                gitMetadata: {
                  gitDirectory: "/Users/example/write/.git",
                  commonDirectory: "/Users/example/write/.git",
                },
              }
            : workspace,
        ),
      },
    });
    const codexTasks = {
      transport: "codex-shared-proxy/v1" as const,
      host: {
        executablePath: "/Users/example/bin/codex",
        executableSha256: "a".repeat(64),
        socketPath: "/Users/example/private/codex.sock",
        expectedCodexHome: "/Users/example/.codex",
      },
      grant: {
        workspaceId: "00000000-0000-4000-8000-000000000003",
        writerRoot: "/Users/example/write",
        writerIdentity: { device: "5", inode: "97" },
        projectId: "00000000-0000-4000-8000-000000000004",
        projectRoot: "/Users/example/write",
        projectIdentity: { device: "5", inode: "97" },
        gitCommonDirectory: "/Users/example/write/.git",
        execution: {
          sandbox: "workspace-write" as const,
          approvalPolicy: "on-request" as const,
        },
        ...taskGrantPolicy(),
        expiresAt: 1_789_517_000_000,
      },
    };
    const now = 1_789_516_800_000;
    const approved = ProductSettingsSchema.parse({
      ...selected,
      tasks: taskPolicy(),
      nativeHosts: {
        ...selected.nativeHosts,
        codex: {
          ...selected.nativeHosts.codex,
          localVerification: {
            executableSha256: "a".repeat(64),
            schemaSha256: "b".repeat(64),
            buildId: "d".repeat(64),
            verifiedAt: new Date(1_789_516_700_000).toISOString(),
          },
        },
        taskRoute: {
          transport: codexTasks.transport,
          socketPath: codexTasks.host.socketPath,
          expectedCodexHome: codexTasks.host.expectedCodexHome,
          workspaceId: codexTasks.grant.workspaceId,
          projectId: codexTasks.grant.projectId,
          observeThreadId: "0e4b2463-5506-47d5-a1a0-b4b84e941301",
          projectRoot: codexTasks.grant.projectRoot,
          projectIdentity: codexTasks.grant.projectIdentity,
          gitCommonDirectory: codexTasks.grant.gitCommonDirectory,
          execution: codexTasks.grant.execution,
          harness: "codex",
          computerGeneration: selected.computer.generation,
          hostGeneration: selected.nativeHosts.generation,
          approvedAt: new Date(now).toISOString(),
          expiresAt: codexTasks.grant.expiresAt,
        },
      },
      setup: {
        ...selected.setup,
        computer: {
          ...selected.setup.computer,
          verified: {
            profile: "fixture",
            configRevision: selected.computer.generation,
            workspaceId: codexTasks.grant.workspaceId,
            runtimeGeneration: "fixture",
            buildId: "e".repeat(64),
            protocol: "fixture",
            verifiedAt: new Date(now).toISOString(),
          },
        },
      },
    });
    const automatic = selectedCodexTaskRouteLaunch(approved, now);
    expect(automatic).toMatchObject(codexTasks);
    // Path-bound approval: a route that froze a live writer witness keeps it
    // for update observation.
    const live = { device: "16777233", inode: "424242" };
    const witnessed = ProductSettingsSchema.parse({
      ...approved,
      nativeHosts: {
        ...approved.nativeHosts,
        taskRoute: { ...approved.nativeHosts.taskRoute!, writerIdentity: live },
      },
    });
    expect(
      selectedCodexTaskRouteLaunch(witnessed, now)?.grant.writerIdentity,
    ).toEqual(live);
    expect(automatic?.grant).not.toHaveProperty("discoverProjectTasks");
    expect(automatic?.grant).not.toHaveProperty(
      "discoverCanonicalProjectTasks",
    );
    expect(automatic?.grant).toMatchObject({
      harness: "codex",
      observeThreadId: "0e4b2463-5506-47d5-a1a0-b4b84e941301",
      configSha256: expect.stringMatching(/^[a-f0-9]{64}$/u),
    });
    const newTasks = taskPolicy();
    newTasks.harnesses.codex!.models.luna = {
      model: "next-model",
      defaultEffort: "high",
    };
    const nextPolicy = ProductSettingsSchema.parse({
      ...approved,
      tasks: newTasks,
    });
    const nextRoute = selectedCodexTaskRouteLaunch(nextPolicy, now);
    expect(nextRoute?.grant.tasks).toEqual(newTasks);
    expect(nextRoute?.grant.configSha256).not.toBe(
      automatic?.grant.configSha256,
    );
    expect(automatic?.grant.tasks).toEqual(taskPolicy());
    const stale = ProductSettingsSchema.parse({
      ...approved,
      computer: { ...approved.computer, generation: 8 },
    });
    expect(selectedCodexTaskRouteLaunch(stale, now)).toBeNull();
  });
});
