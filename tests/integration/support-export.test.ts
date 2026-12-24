// The support report over the real core: the desktop's own command, a real
// `farol serve` that reads its log and its settings, and the file it writes.
import type { ChildProcess } from "node:child_process";
import { createHash } from "node:crypto";
import { once } from "node:events";
import fs from "node:fs/promises";
import { realpathSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { exportSupport } from "../../apps/desktop/bridge/evidence";
import {
  createConfigurationDispatch,
  type ConfigurationDispatchPorts,
} from "../../apps/desktop/configuration/dispatch";
import {
  createConfigurationRequest,
  type ConfigurationRequestPorts,
} from "../../apps/desktop/configuration/request";
import { configurationFailures } from "../../apps/desktop/host/failure";
import { createSupportWithoutCore } from "../../apps/desktop/core/evidence";
import type { SupportExportRequest } from "../../apps/desktop/bridge/wire";
import {
  ProductConfigurationService,
  ProductSettingsStore,
} from "../../apps/desktop/configuration/product";
import { createConfigurationSupport } from "../../apps/desktop/configuration/support";
import { OperationsStore } from "../../apps/desktop/operations/store";
import { openAdmission } from "../support/desktop-admission";
import { goCoreExecutable, RuledConfigurationService } from "../support/rules";
import { scriptedSupportPorts } from "../support/support-configuration-ports";
import { supportHostFacts } from "../../apps/desktop/configuration/facts";
import { SecureMcpConnectorRuntime } from "../../apps/desktop/connector/remote";
import { SYNTHETIC_ROOT_IDENTITY } from "../fixtures/root-identity";

const roots: string[] = [];
const stores: OperationsStore[] = [];

afterEach(async () => {
  for (const store of stores.splice(0)) await store.shutdown(5000);
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

const buildIdentity = {
  schema: 1 as const,
  product: "Farol" as const,
  version: "0.1.0-preview.0",
  bundleId: "io.github.legrch.farol" as const,
  updateChannel: "local-preview-only" as const,
  builtAt: "2026-09-16T09:00:00.000Z",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: "b".repeat(64),
  sourceDirty: false,
  buildId: "c".repeat(64),
};

// The bundled executable as a build declares it: the binary, its declaration
// and the resources closure over both.
async function bundled(root: string) {
  const artifactRoot = path.join(root, "bundle");
  await fs.mkdir(artifactRoot, { mode: 0o700 });
  await fs.copyFile(goCoreExecutable(), path.join(artifactRoot, "farol"));
  await fs.chmod(path.join(artifactRoot, "farol"), 0o755);
  const measured = async (name: string) => {
    const bytes = await fs.readFile(path.join(artifactRoot, name));
    return {
      path: name,
      size: bytes.length,
      sha256: createHash("sha256").update(bytes).digest("hex"),
    };
  };
  const declaration = {
    schema: "farol-core-artifact/1",
    build: {
      buildId: buildIdentity.buildId,
      sourceSHA: buildIdentity.sourceCommit,
      sourceTreeDigest: buildIdentity.sourceTreeDigest,
      platform: {
        goos: process.platform,
        goarch: process.arch === "x64" ? "amd64" : process.arch,
      },
    },
    binary: await measured("farol"),
  };
  await fs.writeFile(
    path.join(artifactRoot, "core-artifact.json"),
    JSON.stringify(declaration),
    { mode: 0o600 },
  );
  const compiledResources = {
    schema: "farol-core-resources/1",
    core: declaration,
    files: [await measured("core-artifact.json"), await measured("farol")],
  };
  const write = createSupportWithoutCore({
    compiledArtifact: declaration,
    compiledResources,
    build: buildIdentity,
    artifactRoot: () => artifactRoot,
  });
  return { artifactRoot, write };
}

type Core = "running" | "none" | "gone";

// What main holds as its settings: the running service, one over a file it
// cannot read, or nothing at all.
async function scene(
  core: Core = "running",
  held: "read" | "unreadable" | "absent" = "read",
  hostFacts: () => object = () => ({}),
) {
  const root = realpathSync(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-support-export-")),
  );
  roots.push(root);
  const configuration = new RuledConfigurationService(
    new ProductSettingsStore({ root: path.join(root, "state") }),
  );
  await configuration.initialize();
  let shown: ProductConfigurationService | null = configuration;
  if (held === "absent") shown = null;
  if (held === "unreadable") {
    const state = path.join(root, "unreadable");
    await fs.mkdir(state, { mode: 0o700 });
    await fs.writeFile(path.join(state, "config.json"), "{", {
      mode: 0o600,
    });
    shown = new ProductConfigurationService(
      new ProductSettingsStore({ root: state }),
    );
    await shown.initialize();
  }
  const { configurationFailure } = configurationFailures(() => shown);
  const store = new OperationsStore(() => configuration.core!.client);
  stores.push(store);
  const sent: SupportExportRequest[] = [];
  // Stands before the request to the running core is written.
  const hooks: { exporting?: () => void } = {};
  const bundle = await bundled(root);
  const chosen = { target: path.join(root, "Farol-Support.json") };
  const handler = createConfigurationSupport(
    scriptedSupportPorts({
      configuration: () => shown,
      configurationFailure,
      selectedSupportExportTarget: async () => chosen.target,
      productTasksState: () => ({ tasks: [{}, {}] }),
      operationsStore: () => store,
      desktopGoCore: () =>
        core === "none"
          ? null
          : {
              exportSupport: (body) => {
                sent.push(body);
                hooks.exporting?.();
                return exportSupport(configuration.core!.client, body);
              },
            },
      supportWithoutCore: (body) => {
        sent.push(body);
        return bundle.write(body);
      },
      buildIdentity,
      runtimeState: () => "ready",
      runtime: () => ({ identity: "farol-runtime" }),
      productAgentCapabilityAvailable: () => false,
      routeBRuntime: () => null,
      taskSurfaceFailures: new Map(),
      hostFacts,
    }),
  );
  // The window's command through every guard main has on its way.
  const dispatch = createConfigurationDispatch({
    configuration: () => shown,
    configurationFailure,
    operationsStore: () => store,
    configurationSupport: () => handler,
    configurationReplyFault: () => "deliver",
    configureProductObserved: (value: unknown) =>
      request.configureNewProductRequest(value),
  } as unknown as ConfigurationDispatchPorts);
  const request = createConfigurationRequest({
    configuration: () => shown,
    configurationFailure,
    desktopAdmission: openAdmission({
      chatGptReadonlyTask: () => false,
      directChatStart: () => false,
      chatGptAttachmentTask: () => false,
      workspaceEdit: () => false,
      codexAgent: () => false,
      hostCheck: () => false,
      connectorStart: () => false,
      engineRestart: () => false,
      engineDown: () => false,
    }),
    deliverConfigurationReply: dispatch.deliverConfigurationReply,
    configureAdmittedProduct: dispatch.configureAdmittedProduct,
  } as unknown as ConfigurationRequestPorts);
  const run = () => dispatch.configureProduct({ kind: "support.export" });
  const written = async () => {
    const content = await fs.readFile(chosen.target);
    return { content, report: JSON.parse(content.toString("utf8")) };
  };
  return {
    root,
    configuration,
    store,
    sent,
    hooks,
    chosen,
    bundle,
    run,
    written,
  };
}

async function addWorkspace(
  configuration: RuledConfigurationService,
  root: string,
  label: string,
) {
  const added = await configuration.addReadonlyWorkspace({ root, label });
  if (added.snapshot.status !== "ready") throw new Error("settings missing");
  return added.snapshot.settings.computer.workspaces.at(-1)!;
}

const read = (workspace: string) => ({
  source: "ChatGPT" as const,
  kind: "computer_workspace_read" as const,
  target: { workspace, relativePath: "original.txt" },
});

describe("content-free support export", () => {
  it("writes the exact build, readiness and log as one private file without owner content", async () => {
    const s = await scene();
    const { configuration, store } = s;
    await configuration.renameComputer("OWNER-TOKEN-CANARY");
    const workspace = await addWorkspace(
      configuration,
      "/Users/private/WORKSPACE-CANARY",
      "LABEL-CANARY",
    );
    const verified = await configuration.recordComputerVerification(
      workspace.workspaceId,
      {
        profile: "computer.local.readonly/1",
        runtimeGeneration: "runtime-1",
        buildId: "c".repeat(64),
        protocol: "readonly-workspace/1",
      },
      { rootIdentity: SYNTHETIC_ROOT_IDENTITY },
    );
    if (verified.snapshot.status !== "ready")
      throw new Error("verified settings missing");
    const host = {
      executableSha256: "d".repeat(64),
      schemaSha256: "e".repeat(64),
      buildId: "c".repeat(64),
    };
    await configuration.recordCodexHost({
      ...host,
      executablePath: "/Users/private/CODEX-CANARY",
      version: "0.153.4",
      protocol: "codex-app-server/v2",
    });
    await configuration.recordCodexHostLiveVerification({
      ...host,
      model: "gpt-6-astra",
    });
    await configuration.recordCodexAgentVerification({
      ...host,
      model: "gpt-6-astra",
      workspaceId: workspace.workspaceId,
      // Native-agent evidence must qualify the generation the identity
      // binding produced.
      computerGeneration: verified.snapshot.settings.computer.generation,
      transport: "codex-native-agent/spawn-prompt-sha256-v1",
      authorityRole: "critic",
      hostRole: "HOST-ROLE-CANARY",
      delegationDigest: "f".repeat(64),
      parentThreadSha256: "1".repeat(64),
      childThreadSha256: "2".repeat(64),
      boundedRunning: true,
      modelTurnsSubmitted: 1,
      fallbackAllowed: false,
      descendantCount: 0,
      resultRefProtocol: "codex-app-server",
      resultRetention: "durable",
      parentDelivery: "acknowledged",
      workspaceEnforcement: "verified",
    });
    store.setWorkspaceLabels([workspace]);
    store.record(
      read(workspace.workspaceId),
      "unknown",
      "ACTION_OUTCOME_UNKNOWN",
      1,
    );
    store.begin({ source: "Setup", kind: "general.update", target: {} });
    expect(await store.flush(5000)).toBe(true);
    const settings = configuration.snapshot();
    if (settings.status !== "ready") throw new Error("settings missing");

    const result = await s.run();

    const { content, report } = await s.written();
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "support.exported",
        fileName: "Farol-Support.json",
        bytes: content.length,
        sha256: createHash("sha256").update(content).digest("hex"),
      },
    });
    expect((await fs.stat(s.chosen.target)).mode & 0o777).toBe(0o600);
    expect(content.toString("utf8")).toBe(
      `${JSON.stringify(report, null, 2)}\n`,
    );
    expect(Object.keys(report)).toEqual([
      "operations",
      "schema",
      "kind",
      "generatedAt",
      "build",
      "runtime",
      "capabilities",
      "embedded",
      "configuration",
      "nativeAgentVerification",
      "tasks",
    ]);
    expect(report).toMatchObject({
      schema: 2,
      kind: "farol_support",
      build: buildIdentity,
      runtime: { state: "ready", errorCode: null, identity: "farol-runtime" },
      embedded: {
        node: process.versions.node,
        electron: null,
        chrome: null,
      },
      tasks: { total: 2, failed: 0, countsFrom: "current" },
      configuration: {
        status: "ready",
        revision: settings.settings.revision,
        general: settings.settings.general,
        computer: {
          workspaceCount: 1,
          readWorkspaceCount: 1,
          writeWorkspaceCount: 0,
          exclusionCount: 0,
        },
      },
      nativeAgentVerification: {
        status: "verified",
        evidence: {
          model: "gpt-6-astra",
          authorityRole: "critic",
          lineage: "verified",
          taskGrantContinuity: "verified",
          workspaceEnforcement: "verified",
        },
      },
    });
    const operations = report.operations;
    expect(
      operations.entries.map((entry: { target: unknown }) => entry.target),
    ).toContainEqual({
      workspace: "LABEL-CANARY",
      workspaceIdentity: createHash("sha256")
        .update(workspace.workspaceId)
        .digest("hex"),
      relativePath: "original.txt",
    });
    // The operations still under way, the export among them, are named by the
    // desktop, which alone knows.
    expect(operations.activeLifecycleIds.slice().sort()).toEqual(
      ["general.update", "support.export"]
        .map(
          (kind) =>
            operations.entries.find(
              (entry: { kind: string }) => entry.kind === kind,
            ).lifecycle.id,
        )
        .sort(),
    );
    // The label names operations, as in the Activity view; nothing else of the
    // owner leaves.
    const { operations: _, ...rest } = report;
    expect(JSON.stringify(rest)).not.toContain("LABEL-CANARY");
    expect(content.toString("utf8")).not.toMatch(
      /OWNER-TOKEN-CANARY|WORKSPACE-CANARY|CODEX-CANARY|HOST-ROLE-CANARY/u,
    );
    expect(content.toString("utf8")).not.toContain(workspace.workspaceId);
  });

  // What ended, and on what, is in no log where the engine is gone.
  it.each(["running", "none"] as const)(
    "says what ended and what it runs on, with a core %s",
    async (core) => {
      const facts = {
        osVersion: "15.1.0",
        engineSha256: "d".repeat(64),
        update: { phase: "failed", code: "UPDATE_NETWORK_FAILURE" },
        tunnel: {
          current: false,
          wasRunning: true,
          unresolved: true,
          exited: true,
          exitCode: 1,
        },
        ends: [
          {
            at: "2026-12-23T10:00:00.000Z",
            source: "go-backend",
            phase: "active",
            event: "child-close",
            code: "backend_child_closed",
            state: "observed",
            signal: "SIGKILL",
            forced: false,
          },
        ],
      };
      const s = await scene(core, "read", () => facts);
      expect(await s.run()).toMatchObject({ ok: true });
      const { report } = await s.written();
      expect(report).toMatchObject({
        system: { osVersion: facts.osVersion },
        engine: { sha256: facts.engineSha256 },
        update: facts.update,
        tunnel: facts.tunnel,
        ends: facts.ends,
      });
    },
  );

  it("does not say running of the tunnel of a core that is gone", async () => {
    // As the desktop keeps it: the dead core's last observation still stands.
    const link = {
      tunnel: {} as never,
      connection: { seen: { running: true, unresolved: false } as never },
      backendAvailable: false,
    };
    const tunnel = new SecureMcpConnectorRuntime(
      { root: "/r", homePath: "/h", tempPath: "/t" },
      { core: () => link },
    );
    const s = await scene("gone", "read", () =>
      supportHostFacts({
        systemVersion: () => undefined,
        engine: () => {
          throw new Error("undeclared");
        },
        update: () => ({ phase: "unavailable" }) as never,
        tunnel: () => tunnel.lastKnown(),
        ends: () => [],
      }),
    );
    expect(await s.run()).toMatchObject({ ok: true });
    const { report } = await s.written();
    expect((report as { tunnel?: unknown }).tunnel).toEqual({
      current: false,
      wasRunning: true,
      unresolved: false,
    });
  });

  it("names a removed folder's operations as unknown, whatever the desktop queued", async () => {
    const s = await scene();
    const workspace = await addWorkspace(
      s.configuration,
      path.join(s.root, "workspace"),
      "Shared",
    );
    s.store.setWorkspaceLabels([workspace]);
    s.store.record(
      read(workspace.workspaceId),
      "unknown",
      "ACTION_OUTCOME_UNKNOWN",
      1,
    );
    expect(await s.store.flush(5000)).toBe(true);
    await s.configuration.removeWorkspace(workspace.workspaceId);

    await s.run();

    const { content, report } = await s.written();
    expect(report.operations.entries[0]).toMatchObject({
      outcome: "unknown",
      target: { workspace: "[unknown workspace]" },
    });
    expect(report.operations.entries[0].target).toEqual({
      workspace: "[unknown workspace]",
    });
    expect(content.toString("utf8")).not.toContain("original.txt");
  });

  it("refuses to replace a symbolic-link destination", async () => {
    const s = await scene();
    const real = path.join(s.root, "real.json");
    await fs.writeFile(real, "preserve\n", { mode: 0o600 });
    await fs.symlink(real, s.chosen.target);

    expect(await s.run()).toMatchObject({
      ok: false,
      error: "SUPPORT_EXPORT_FAILED",
    });

    await expect(fs.readFile(real, "utf8")).resolves.toBe("preserve\n");
    await expect(
      exportSupport(s.configuration.core!.client, s.sent[0]!),
    ).rejects.toThrow("SUPPORT_EXPORT_UNSAFE");
    await expect(fs.readFile(real, "utf8")).resolves.toBe("preserve\n");
  });

  it("refuses a failing sink without leaving files", async () => {
    const s = await scene();
    const locked = path.join(s.root, "locked");
    await fs.mkdir(locked, { mode: 0o500 });
    s.chosen.target = path.join(locked, "support.json");
    try {
      expect(await s.run()).toMatchObject({
        ok: false,
        error: "SUPPORT_EXPORT_FAILED",
      });
      await expect(fs.readdir(locked)).resolves.toEqual([]);
    } finally {
      await fs.chmod(locked, 0o700);
    }
  });

  it.each([
    ["there is no core", "none" as const],
    ["the core is gone before the command left", "gone" as const],
  ])("writes through the bundled executable where %s", async (_label, core) => {
    const s = await scene(core);
    await s.configuration.renameComputer("OWNER-TOKEN-CANARY");
    s.store.begin({ source: "Setup", kind: "general.update", target: {} });
    if (core === "gone") {
      await s.store.shutdown(5000);
      await s.configuration.core!.client.close();
    }

    const result = await s.run();

    const { content, report } = await s.written();
    expect(result).toMatchObject({
      ok: true,
      evidence: {
        kind: "support.exported",
        fileName: "Farol-Support.json",
        bytes: content.length,
        sha256: createHash("sha256").update(content).digest("hex"),
      },
    });
    expect((await fs.stat(s.chosen.target)).mode & 0o777).toBe(0o600);
    expect(report).toMatchObject({
      build: buildIdentity,
      configuration: { error: "SETTINGS_READ_FAILED" },
      operations: {
        entries: [],
        readIncomplete: true,
        activeLifecycleIds: [],
      },
      tasks: { total: 2 },
    });
    expect(content.toString("utf8")).not.toContain("OWNER-TOKEN-CANARY");
  });

  it.each([
    ["the settings cannot be read", "none", "unreadable"],
    ["main holds no settings object", "none", "absent"],
    // A core that fails to start ends startup; this is a window without one.
    ["no core was ever started", "none", "read"],
    ["the core was lost while running", "running", "read"],
  ] as const)(
    "gives a file through the one-shot run when %s",
    async (_label, core, held) => {
      const s = await scene(core, held);
      if (core === "running") await s.configuration.stopCore();

      const result = await s.run();

      const { content, report } = await s.written();
      expect(result).toMatchObject({
        ok: true,
        snapshot: {
          status: held === "read" ? "ready" : "error",
        },
        evidence: {
          kind: "support.exported",
          bytes: content.length,
          withoutCore: true,
        },
      });
      expect(report).toMatchObject({
        build: buildIdentity,
        operations: { entries: [], readIncomplete: true },
      });
      // Lost, the core is asked once and never got the command.
      expect(s.sent).toHaveLength(core === "running" ? 2 : 1);
    },
  );

  // The process of the running core, to end it as a crash would.
  const engineProcess = (configuration: RuledConfigurationService) =>
    (configuration.core!.client as unknown as { child: ChildProcess }).child;

  it("gives a file through the one-shot run after the engine process died", async () => {
    const s = await scene();
    const child = engineProcess(s.configuration);
    const closed = once(child, "close");
    child.kill("SIGKILL");
    await closed;

    expect(await s.run()).toMatchObject({
      ok: true,
      evidence: { kind: "support.exported", withoutCore: true },
    });

    const { report } = await s.written();
    expect(report).toMatchObject({
      build: buildIdentity,
      operations: { readIncomplete: true },
    });
    expect(s.sent).toHaveLength(2);
  });

  it("leaves the answer unknown when the engine dies with the export request, and the next save writes", async () => {
    const s = await scene();
    const child = engineProcess(s.configuration);
    // Stopped before the request is written and killed after: the request is
    // sent, and no answer to it can have been given. No race decides this.
    s.hooks.exporting = () => {
      child.kill("SIGSTOP");
      setImmediate(() => child.kill("SIGKILL"));
    };

    expect(await s.run()).toMatchObject({
      ok: false,
      error: "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
    });
    // Nothing was run a second time and nothing was written.
    expect(s.sent).toHaveLength(1);
    await expect(fs.access(s.chosen.target)).rejects.toThrow("ENOENT");

    expect(await s.run()).toMatchObject({
      ok: true,
      evidence: { kind: "support.exported", withoutCore: true },
    });
    const { content, report } = await s.written();
    expect(report).toMatchObject({ build: buildIdentity });
    expect((await fs.stat(s.chosen.target)).mode & 0o777).toBe(0o600);
    expect(content.toString("utf8")).toBe(
      `${JSON.stringify(report, null, 2)}\n`,
    );
  }, 90_000);

  it("keeps the writer's refusals and starts nothing that fails the recheck", async () => {
    const s = await scene("none");
    const real = path.join(s.root, "real.json");
    await fs.writeFile(real, "preserve\n", { mode: 0o600 });
    await fs.symlink(real, s.chosen.target);
    expect(await s.run()).toMatchObject({
      ok: false,
      error: "SUPPORT_EXPORT_FAILED",
    });
    await expect(s.bundle.write(s.sent[0]!)).rejects.toThrow(
      "SUPPORT_EXPORT_UNSAFE",
    );
    await expect(fs.readFile(real, "utf8")).resolves.toBe("preserve\n");

    await fs.rm(s.chosen.target);
    await fs.appendFile(path.join(s.bundle.artifactRoot, "farol"), "x");
    await expect(s.bundle.write(s.sent[0]!)).rejects.toThrow(
      "SUPPORT_EXPORT_FAILED",
    );
    await expect(fs.access(s.chosen.target)).rejects.toThrow("ENOENT");
  });
});
