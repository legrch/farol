import type { CodexTaskRouteLaunch } from "../../../src/modules/computer/infra/mcp/launch-contract";
import type { ProductSettings } from "../../../src/pkg/product-settings/contract";
import { identityBoundWorkspaces } from "../host/workspaces";
import { COMPUTER_TASK_GRANT_LIFETIME_MS } from "../../../src/modules/computer/infra/repo/settings";
import { resolveOwnerTaskModel } from "../configuration/owner";

const AUTHORITY_LIFETIME_MS = COMPUTER_TASK_GRANT_LIFETIME_MS;

export function selectedCodexTaskRouteLaunch(
  settings: ProductSettings,
  now: number,
): CodexTaskRouteLaunch | null {
  const selected = settings.nativeHosts.taskRoute;
  const host = settings.nativeHosts.codex;
  const resolved = resolveOwnerTaskModel(settings, { harness: "codex" });
  if (
    resolved.status !== "ready" ||
    !selected ||
    selected.harness !== "codex" ||
    !host?.localVerification ||
    selected.hostGeneration !== settings.nativeHosts.generation ||
    selected.computerGeneration !== settings.computer.generation ||
    selected.expiresAt <= now ||
    selected.expiresAt > now + AUTHORITY_LIFETIME_MS ||
    settings.setup.computer.verified?.workspaceId !== selected.workspaceId ||
    settings.setup.computer.verified.configRevision !==
      settings.computer.generation
  ) {
    return null;
  }
  const workspace = identityBoundWorkspaces(settings.computer.workspaces).find(
    (entry) => entry.workspaceId === selected.workspaceId,
  );
  if (
    !workspace ||
    workspace.gitMetadata?.commonDirectory !== selected.gitCommonDirectory ||
    (selected.execution.sandbox === "workspace-write" &&
      workspace.access !== "write")
  ) {
    return null;
  }
  return {
    transport: "codex-shared-proxy/v1",
    host: {
      executablePath: host.executablePath,
      executableSha256: host.executableSha256,
      socketPath: selected.socketPath,
      expectedCodexHome: selected.expectedCodexHome,
    },
    grant: {
      workspaceId: workspace.workspaceId,
      writerRoot: workspace.root,
      // The route's frozen live witness (path-bound approval); routes saved
      // before it fall back to the saved pair. Update drains observe it.
      writerIdentity: selected.writerIdentity ?? workspace.rootIdentity,
      projectId: selected.projectId,
      ...(selected.observeThreadId === undefined
        ? {}
        : { observeThreadId: selected.observeThreadId }),
      projectRoot: selected.projectRoot,
      projectIdentity: selected.projectIdentity,
      gitCommonDirectory: selected.gitCommonDirectory,
      execution: selected.execution,
      harness: "codex",
      tasks: resolved.tasks,
      configSha256: resolved.configSha256,
      expiresAt: selected.expiresAt,
    },
  };
}
