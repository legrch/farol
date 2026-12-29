import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import {
  BUDGETS,
  Peer,
  WitnessDiagnostics,
  diagnosticCode,
  differing,
  expecting,
} from "./go-computer-mcp.diagnostics.ts";
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import {
  startDesktopGoCore,
  type DesktopGoCore,
} from "../../apps/desktop/core/host.ts";
import type { BrowserDriver } from "../../apps/desktop/bridge/chat/browser.ts";
import { parseCoreArtifactDeclaration } from "../../apps/desktop/resources/attested.ts";
import type { Client } from "../../apps/desktop/bridge/client.ts";
import { loadConnectorLaunch } from "../../apps/desktop/mcp/engine/launch.ts";
import {
  connectStandIn,
  mcpCommands,
  restoreLaunch,
  standIn,
} from "../support/connect.ts";
import {
  approving,
  openSettingsCore,
  OwnerConfigurationService,
  tellCore,
  type SettingsCore,
} from "../support/settings.ts";
import { ProductSettingsStore } from "../../apps/desktop/configuration/product.ts";
import type { BuildIdentity } from "../../apps/desktop/ipc/shell/identity.ts";
import { OperationsStore } from "../../apps/desktop/operations/store.ts";

import { configuredMcp } from "./lib/configured-mcp.mjs";
import { createOrdinaryGitEnvironment } from "../fixtures/ordinary-git-environment.mjs";
import {
  runGitShellJourney,
  runShellControlJourney,
  verifyGitWorkspaceScopes,
} from "./go-git-shell-journey.ts";

type JSONValue =
  null | boolean | number | string | JSONValue[] | { [key: string]: JSONValue };
type RecordValue = { [key: string]: JSONValue };
function object(value: unknown): RecordValue {
  assert.ok(value && typeof value === "object" && !Array.isArray(value));
  return value as RecordValue;
}
const hash = (bytes: string | Buffer) =>
  createHash("sha256").update(bytes).digest("hex");

export async function run(input: {
  artifactRoot: string;
  build: BuildIdentity;
  artifact: unknown;
  output: string;
  report: Record<string, unknown>;
  shell?: { support: unknown; resources: unknown };
  commandsDisabled?: true;
}) {
  // The Shell journeys need macOS; the file journey runs on Linux too.
  if (input.shell || process.platform !== "linux") {
    assert.equal(process.platform, "darwin");
    assert.equal(process.arch, "arm64");
  }
  const diagnostics = new WitnessDiagnostics(
    input.report,
    async (serialized) => {
      // Same-directory rename prevents a crash leaving partial JSON. Writes are serialized.
      const pending = path.join(input.output, "report.pending.json");
      await fs.writeFile(pending, serialized, { mode: 0o600 });
      await fs.rename(pending, path.join(input.output, "report.json"));
    },
  );
  await diagnostics.checkpoint("journey-before");
  // Profile qualification rejects writable ancestors such as /private/tmp.
  // Reuse the established host-integration fixture parent under this checkout.
  const parent = path.resolve(input.output, "../../tmp");
  await fs.mkdir(parent, { recursive: true, mode: 0o700 });
  const temporary = await fs.realpath(
    await fs.mkdtemp(path.join(parent, "go-mcp-journey-")),
  );
  await fs.chmod(temporary, 0o700);
  const gitFixture = input.shell
    ? await createOrdinaryGitEnvironment({
        parent: temporary,
        managedWriter: false,
      })
    : null;
  const home = gitFixture?.home ?? path.join(temporary, "home"),
    stateRoot = path.join(temporary, "state"),
    workspace = path.join(temporary, "workspace"),
    // The files of the stand-in for tunnel-client.
    connection = path.join(temporary, "connection");
  for (const root of [home, stateRoot, workspace, connection])
    await fs.mkdir(root, { mode: 0o700, recursive: true });
  const initialRoot = await fs.lstat(temporary, { bigint: true });
  const peers: Peer[] = [];
  let seed: SettingsCore | undefined;
  let host: DesktopGoCore | undefined,
    recorder: OperationsStore | undefined,
    hostClosed = false,
    providerCalls = 0,
    passed = false;
  const observations: Record<string, unknown>[] = [];
  const backendLifecycle: Record<string, unknown>[] = [];
  input.report.backendLifecycle = backendLifecycle;
  input.report.journey = { temporary, observations };
  Object.defineProperty(input.report, "requests", {
    enumerable: true,
    get: () => peers.map((peer) => peer.snapshot()),
  });
  const go = {
    start: "not-requested",
    close: "not-requested",
    retirement: "unobserved",
    terminal: "not-exposed-by-host",
  };
  input.report.go = go;
  // The command the connector was configured with, run as tunnel-client runs it.
  const spawnPeer = (mcp: { command: string; args: string[] }) => {
    const child = spawn(mcp.command, mcp.args, {
      cwd: home,
      env: { HOME: home, PATH: "/usr/bin:/bin", TMPDIR: home },
      stdio: "pipe",
    });
    const peer = new Peer(child, diagnostics);
    peers.push(peer);
    return peer;
  };
  let hostCloseResult: Promise<void> | undefined;
  const closeHost = (): Promise<void> => {
    hostCloseResult ??= (async () => {
      assert.ok(host);
      go.close = "requested-outcome-unknown";
      await diagnostics.stage(
        "go-close",
        BUDGETS.hostCleanup,
        "HOST_CLEANUP_UNCONFIRMED",
        async () => {
          // The closing flush ends the core's observing of process ends, so it
          // belongs here alone. A host that failed is still closed.
          const flushed = await recorder?.shutdown(5000);
          await host!.close();
          assert.notEqual(flushed, false);
          hostClosed = true;
          go.close = "returned";
          // Public host close aggregates retirement and child drain. It exposes no
          // individual ACK/terminal facts; do not manufacture them from MCP EOF.
          go.retirement = "host-close-returned-no-separate-receipt";
        },
        true,
      );
    })();
    return hostCloseResult;
  };
  Object.defineProperty(input.report, "unresolvedEffects", {
    enumerable: true,
    get: () => {
      const unresolved: unknown[] = peers.flatMap((peer, index) => [
        ...peer.requests
          .filter(
            (request) =>
              request.state === "failed-outcome-unknown" &&
              request.stdinWrite !== "not-submitted" &&
              request.response === "unobserved",
          )
          .map((request) => ({
            peer: index,
            id: request.id,
            method: request.method,
            ...(request.tool ? { tool: request.tool } : {}),
            state: "reply-unknown-never-retry",
          })),
        ...(peer.terminalFacts
          ? []
          : [{ peer: index, state: "mcp-terminal-unknown" }]),
      ]);
      if (host && !hostClosed)
        unresolved.push({
          state: "go-close-unconfirmed",
        });
      if (go.start === "requested-outcome-unknown")
        unresolved.push({ state: "go-start-unconfirmed" });
      return unresolved;
    },
  });
  let primary: unknown;
  const save = () => diagnostics.checkpoint("journey-final");
  let socketRoot: string | undefined,
    socketIdentity: import("node:fs").BigIntStats | undefined;
  try {
    diagnostics.step("FIXTURE_FILES");
    await fs.writeFile(
      path.join(workspace, "AGENTS.md"),
      "Synthetic repository instructions.\n",
      { mode: 0o600 },
    );
    await fs.writeFile(
      path.join(workspace, "note space 日本語.md"),
      "computer-route-synthetic\n",
      { mode: 0o600 },
    );
    // Go writes the document: a core of the same build, with a disposable
    // profile of its own, serves the state directory until the host runs.
    diagnostics.step("SETTINGS_CORE_START");
    const artifact = parseCoreArtifactDeclaration(input.artifact);
    seed = await openSettingsCore({
      executable: path.join(input.artifactRoot, artifact.binary.path),
      buildId: artifact.build.buildId,
      stateDirectory: stateRoot,
      home,
      ...(process.platform === "linux" ? { parent: temporary } : {}),
    });
    diagnostics.step("SETTINGS_INITIALIZE");
    let configuration = new OwnerConfigurationService(
      new ProductSettingsStore({ root: stateRoot }),
      { homeDirectory: home },
    );
    await diagnostics.stage(
      "settings-initialize",
      BUDGETS.initialize,
      "WITNESS_PHASE_UNKNOWN",
      async () => {
        await configuration.initialize();
        configuration.attachDocuments(approving(seed!.documents));
        assert.equal((await seed!.documents.publish()).status, "done");
      },
    );
    const settings = () => {
      const snapshot = configuration.snapshot();
      assert.equal(snapshot.status, "ready");
      if (snapshot.status !== "ready") throw new Error("SETTINGS_UNAVAILABLE");
      return snapshot.settings;
    };
    diagnostics.step("WORKSPACE_APPROVAL");
    const stat = await fs.lstat(workspace, { bigint: true });
    assert.equal(
      (
        await configuration.addReadonlyWorkspace({
          root: workspace,
          label: "Synthetic MCP workspace",
          rootIdentity: { device: String(stat.dev), inode: String(stat.ino) },
        })
      ).ok,
      true,
    );
    const workspaceId = settings().computer.workspaces[0]!.workspaceId;
    assert.equal(
      (await configuration.updateWorkspaceAccess(workspaceId, "write")).ok,
      true,
    );
    let gitWorkspaceId: string | undefined;
    if (gitFixture) {
      const info = await fs.lstat(home, { bigint: true });
      assert.equal(
        (await configuration.updateComputerFilePolicy("approved-roots-v1")).ok,
        true,
      );
      assert.equal(
        (
          await configuration.updateComputerCommands(
            input.commandsDisabled ? "none" : "workspace",
          )
        ).ok,
        true,
      );
      assert.equal(
        (
          await configuration.addReadonlyWorkspace({
            root: home,
            label: "Synthetic ordinary Git HOME",
            rootIdentity: { device: String(info.dev), inode: String(info.ino) },
          })
        ).ok,
        true,
      );
      gitWorkspaceId = settings().computer.workspaces.find(
        (w) => w.root === home,
      )!.workspaceId;
      assert.equal(
        (await configuration.updateWorkspaceAccess(gitWorkspaceId, "write")).ok,
        true,
      );
    }
    diagnostics.step("SETTINGS_CORE_CLOSE");
    await seed.close();
    seed = undefined;
    configuration = new OwnerConfigurationService(
      new ProductSettingsStore({ root: stateRoot }),
      { homeDirectory: home },
    );
    await configuration.initialize();
    const forbidden = async (): Promise<never> => {
      providerCalls++;
      throw new Error("PROVIDER_FORBIDDEN");
    };
    const driver: BrowserDriver = {
      prepare: forbidden,
      verifySend: forbidden,
      send: forbidden,
      observe: forbidden,
      cancel: forbidden,
      dispose: forbidden,
    };
    diagnostics.step("HOST_START");
    go.start = "requested-outcome-unknown";
    host = await diagnostics.stage(
      "go-start",
      BUDGETS.initialize,
      "HOST_STARTUP_UNKNOWN",
      async () => {
        // Retain the returned owner even if its after-checkpoint cannot persist.
        host = await startDesktopGoCore({
          previousHostDrainConfirmed: true,
          onLifecycleObservation: (observation) => {
            backendLifecycle.push({
              source: observation.source,
              phase: observation.phase,
              event: observation.event,
              code: observation.code,
              state: observation.state,
              exitCode: observation.exitCode,
              signal: observation.signal,
              forced: observation.forced,
              hostLifetimeId: observation.hostLifetimeId,
              childLaunchId: observation.childLaunchId,
            });
          },
          artifactRoot: input.artifactRoot,
          compiledArtifact: input.artifact,
          ...(input.shell
            ? {
                compiledResources: input.shell.resources,
                compiledShell: { support: input.shell.support },
              }
            : {}),
          build: input.build,
          stateRoot,
          home,
          settings,
          computerId: () => settings().computer.computerId,
          browser: () => ({ driver, withdraw: () => undefined }),
        });
        go.start = "returned";
        return host;
      },
    );
    diagnostics.step("HOST_FACTS");
    // The settings owner asks its changes of the host's core, as main does.
    configuration.attachDocuments(approving(host.documents));
    // No desktop runs here to push what it knows.
    await tellCore(
      host.operationsLink as unknown as Pick<Client, "request">,
      1,
    );
    if (gitWorkspaceId) {
      diagnostics.step("GIT_WORKSPACES");
      await verifyGitWorkspaceScopes({
        configuration,
        host,
        workspaceIds: [workspaceId, gitWorkspaceId],
        buildId: input.build.buildId,
        observe: async (value) => {
          observations.push(value);
          await diagnostics.checkpoint("workspace-verification");
        },
      });
      // Mirror the Settings flow: Commands includes Git, but the Go owner
      // still requires the verified workspace's explicit durable grant.
      if (!input.commandsDisabled) {
        assert.equal(
          (await configuration.updateWorkspaceGitHistory(gitWorkspaceId, true))
            .ok,
          true,
        );
        await verifyGitWorkspaceScopes({
          configuration,
          host,
          workspaceIds: [workspaceId, gitWorkspaceId],
          buildId: input.build.buildId,
          observe: async (value) => {
            observations.push(value);
            await diagnostics.checkpoint("workspace-verification-after-git");
          },
        });
      }
    }
    diagnostics.step("WORKSPACE_LABELS");
    // The normal desktop publishes workspace labels to the shared operations
    // store before the separate MCP adapter starts. This headless host has no
    // desktop renderer, so reproduce that owner publication explicitly.
    recorder = new OperationsStore(() => host!.operationsLink);
    recorder.setWorkspaceLabels(settings().computer.workspaces);
    assert.equal(await recorder.flush(5000), true);
    diagnostics.step("CONNECTOR_CONNECT");
    // Go alone opens a session: it is connected as the owner's Connect does.
    const core = host.operationsLink as unknown as Pick<Client, "request">;
    const { challenge, launchFile, mcp } = await diagnostics.stage(
      "go-connector-open",
      BUDGETS.initialize,
      "HOST_OPEN_UNKNOWN",
      async () => {
        const { challenge } = await connectStandIn(
          async (method, body) => {
            const answer = await core.request(method, body, {
              operationId: randomUUID(),
              timeoutMs: 30_000,
            });
            assert.equal(answer.status, "ok", answer.code ?? method);
            return answer.data;
          },
          {
            root: connection,
            home,
            executable: await standIn(connection, "publish();\n"),
          },
        );
        await host!.documents.refresh();
        const commands = await mcpCommands(connection);
        assert.equal(commands.length, 1);
        const mcp = await configuredMcp(
          commands[0]!,
          path.join(input.artifactRoot, artifact.binary.path),
        );
        return { challenge, launchFile: mcp.launchFile, mcp };
      },
    );
    diagnostics.step("CONNECTOR_LAUNCH");
    const { launch, sha256: launchSha256 } = loadConnectorLaunch(launchFile);
    const opened = launch.opened;
    assert.equal(opened.endpoint.binding.buildId, input.build.buildId);
    socketRoot = path.dirname(opened.endpoint.socketPath);
    socketIdentity = await fs.lstat(socketRoot, { bigint: true });
    observations.push({
      stage: "go-published",
      binding: opened.endpoint.binding,
      execution: opened.execution,
      launchSha256,
    });
    const connect = async () => {
      await diagnostics.checkpoint("mcp-spawn-before");
      const peer = spawnPeer(mcp);
      await diagnostics.checkpoint("mcp-spawn-after");
      await peer.initialize();
      await diagnostics.checkpoint("mcp-initialize-returned", {
        stdioReady: "initialize-response-observed",
        socketHandshake: "not-separately-observed",
      });
      return peer;
    };
    diagnostics.step("MCP_CONNECT");
    let peer = await connect();
    diagnostics.step("MCP_TOOLS");
    const tools = await peer.request("tools/list", {});
    assert.ok(Array.isArray(tools.tools));
    const names = tools.tools.map((value) => object(value).name);
    for (const name of [
      "computer_workspace_catalogue",
      "computer_workspace_bootstrap",
      "computer_workspace_list",
      "computer_workspace_read",
      "computer_workspace_search",
      "computer_workspace_write",
      "computer_workspace_edit",
      "computer_workspace_remove",
      "computer_mutation_read",
      "computer_workspace_diagnostic_read",
    ])
      assert.ok(names.includes(name), name);
    assert.ok(!names.includes("computer_workspace_shell_start"));
    if (gitFixture && gitWorkspaceId) {
      diagnostics.step("SHELL_JOURNEY");
      for (const name of [
        "computer_shell_start",
        "computer_shell_read",
        "computer_shell_cancel",
      ])
        assert.ok(names.includes(name), name);
      if (input.commandsDisabled) {
        const operationId = randomUUID();
        const denied = await peer.call(
          "computer_shell_start",
          {
            operationId,
            workspaceId: gitWorkspaceId,
            relativeCwd: path.relative(gitFixture.home, gitFixture.writer),
            write: true,
            command: "printf forbidden > disabled-command-canary.txt",
          },
          true,
        );
        observations.push({
          stage: "commands-disabled",
          operationId,
          status: denied.status,
          code: denied.code,
        });
        await diagnostics.checkpoint("commands-disabled-result");
        assert.equal(denied.status, "refused");
        assert.ok(
          ["AUTHORITY_COMMAND_DENIED", "AUTHORITY_CAPABILITY_DENIED"].includes(
            String(denied.code),
          ),
        );
        assert.equal(denied.retry, "never");
        await assert.rejects(
          fs.lstat(path.join(gitFixture.writer, "disabled-command-canary.txt")),
          { code: "ENOENT" },
        );
      } else {
        const outsideShell = await peer.request("tools/call", {
          name: "computer_shell_start",
          arguments: {
            operationId: randomUUID(),
            workspaceId: gitWorkspaceId,
            relativeCwd: "../outside",
            write: false,
            command: "printf forbidden",
          },
        });
        assert.equal(outsideShell.isError, true);
        observations.push({
          stage: "outside-shell-cwd-refused",
          isError: true,
        });
        await runGitShellJourney({
          peer,
          fixture: gitFixture,
          workspaceId: gitWorkspaceId,
          report: input.report,
          checkpoint: () => diagnostics.checkpoint("git-shell-progress"),
        });
        await diagnostics.stage(
          "go-process-audit",
          BUDGETS.request,
          "PROCESS_AUDIT_WITNESS_FAILED",
          async () => {
            const operationId = object(input.report.gitShell).operationId;
            assert.equal(typeof operationId, "string");
            const store = new OperationsStore(() => host!.operationsLink);
            try {
              const context = host!.historyContext;
              assert.ok(context, "verified Go context is unavailable");
              const deadline = Date.now() + 12000;
              let observed = false;
              while (Date.now() < deadline && !observed) {
                const snapshot = await store.snapshot(5000);
                const terminal = snapshot.entries.find(
                  (entry) =>
                    "schema" in entry &&
                    entry.kind === "computer.process.terminal" &&
                    entry.operationRef?.operationId === operationId &&
                    entry.exit?.kind === "code" &&
                    entry.exit.value === 0,
                );
                if (terminal && "schema" in terminal) {
                  assert.equal(
                    terminal.operationRef?.backendGeneration,
                    context.backendGeneration,
                  );
                  assert.equal(
                    terminal.auditDetails?.command.state,
                    "withheld",
                  );
                  assert.equal(
                    terminal.auditDetails.command.reason,
                    "inline_body",
                  );
                  assert.equal("text" in terminal.auditDetails.command, false);
                  assert.equal(terminal.auditDetails.stdout.state, "filtered");
                  assert.equal(
                    terminal.auditDetails.stdout.text,
                    `git-shell-accepted=${object(input.report.gitShell).commit}\n`,
                  );
                  assert.equal(terminal.auditDetails.stderr.state, "filtered");
                  assert.equal(terminal.auditDetails.stderr.text ?? "", "");
                  observed = true;
                }
                if (!observed)
                  await new Promise((resolve) => setTimeout(resolve, 250));
              }
              assert.ok(observed, "original terminal fact was not recorded");
              observations.push({
                stage: "original-process-terminal-in-activity",
                operationId,
              });
            } finally {
              assert.equal(await store.flush(5000), true);
            }
          },
        );
        await runShellControlJourney({
          peer,
          workspaceId: gitWorkspaceId,
          relativeCwd: path.relative(gitFixture.home, gitFixture.writer),
          report: input.report,
          checkpoint: () => diagnostics.checkpoint("shell-control-progress"),
        });
      }
    }
    diagnostics.step("WORKSPACE_READS");
    const catalogue = await peer.call("computer_workspace_catalogue", {});
    assert.equal(catalogue.status, "ok");
    assert.deepEqual(catalogue.context, {
      profileId: opened.endpoint.binding.profileId,
      backendGeneration: opened.endpoint.binding.backendGeneration,
    });
    const list = await peer.call("computer_workspace_list", {
      workspaceId,
      relativePath: ".",
    });
    assert.deepEqual(object(list.data).entries, [
      "AGENTS.md",
      "note space 日本語.md",
    ]);
    const outside = await peer.request("tools/call", {
      name: "computer_workspace_read",
      arguments: { workspaceId, relativePath: "../outside" },
    });
    assert.equal(outside.isError, true);
    observations.push({ stage: "outside-workspace-refused", isError: true });
    const bootstrap = await peer.call("computer_workspace_bootstrap", {
      workspaceId,
      relativeDirectory: ".",
    });
    assert.equal(object(bootstrap.data).complete, true);
    const read = await peer.call("computer_workspace_read", {
      workspaceId,
      relativePath: "note space 日本語.md",
    });
    assert.equal(object(read.data).text, "computer-route-synthetic\n");
    const search = await peer.call("computer_workspace_search", {
      workspaceId,
      relativePath: ".",
      pattern: "computer-route-synthetic",
    });
    assert.ok(
      Array.isArray(object(search.data).matches) &&
        (object(search.data).matches as JSONValue[]).length === 1,
    );
    diagnostics.step("CONNECTOR_VERIFY");
    const verified = await peer.call("farol_connector_verify", {
      workspaceId,
      challenge,
    });
    assert.equal(
      object(object(verified.data).receipt).workspaceId,
      workspaceId,
    );
    diagnostics.step("WORKSPACE_WRITES");
    const createId = randomUUID(),
      target = "round trip.md",
      original = "old synthetic content\n";
    const created = await peer.call("computer_workspace_write", {
      operationId: createId,
      workspaceId,
      relativePath: target,
      content: original,
      expectedSha256: null,
    });
    assert.equal(object(created.data).phase, "completed");
    assert.equal(object(created.data).publication, "durable");
    assert.equal(
      await fs.readFile(path.join(workspace, target), "utf8"),
      original,
    );
    await peer.call(
      "computer_workspace_write",
      {
        operationId: createId,
        workspaceId,
        relativePath: target,
        content: "duplicate",
        expectedSha256: null,
      },
      true,
    );
    assert.equal(
      await fs.readFile(path.join(workspace, target), "utf8"),
      original,
    );
    const edited = await peer.call("computer_workspace_edit", {
      operationId: randomUUID(),
      workspaceId,
      relativePath: target,
      expectedSha256: hash(original),
      edits: [{ oldText: "old", newText: "new" }],
    });
    assert.equal(object(edited.data).phase, "completed");
    const finalBytes = await fs.readFile(path.join(workspace, target));
    assert.equal(finalBytes.toString(), "new synthetic content\n");
    const conflict = await peer.call(
      "computer_workspace_write",
      {
        operationId: randomUUID(),
        workspaceId,
        relativePath: target,
        content: "must not overwrite",
        expectedSha256: hash(original),
      },
      true,
    );
    assert.equal(conflict.code, "WORKSPACE_MUTATION_CONFLICT");
    assert.equal(
      await fs.readFile(path.join(workspace, target), "utf8"),
      "new synthetic content\n",
    );
    const readback = await peer.call("computer_workspace_read", {
      workspaceId,
      relativePath: target,
    });
    assert.equal(object(readback.data).text, "new synthetic content\n");
    observations.push({
      stage: "sha-conflict-and-mcp-readback",
      code: conflict.code,
    });
    diagnostics.step("MCP_RECONNECT");
    await peer.close();
    peer = await connect();
    const replay = await peer.call("computer_mutation_read", {
      operationId: createId,
      workspaceId,
      relativePath: target,
    });
    const originalResult = object(created.data),
      observedResult = object(replay.data);
    // The adapter keeps the engine's call identity to itself; the request of
    // each answer still tells the two calls apart.
    expecting("MCP_REPLAY_CALL_REUSED", () => {
      for (const { requestId } of [created, replay])
        assert.ok(typeof requestId === "string" && requestId !== "");
      assert.notEqual(replay.requestId, created.requestId);
    });
    expecting("MCP_ANSWER_ECHOES_THE_CALL", () => {
      for (const data of [originalResult, observedResult])
        for (const name of ["callId", "execution", "origin"])
          assert.equal(Object.hasOwn(data, name), false);
    });
    input.report.differs = differing(originalResult, observedResult);
    expecting("MCP_REPLAY_DIFFERS", () =>
      assert.deepEqual(observedResult, originalResult),
    );
    const replayed = await fs.readFile(path.join(workspace, target));
    expecting("MCP_REPLAY_CHANGED_THE_FILE", () =>
      assert.deepEqual(replayed, finalBytes),
    );
    observations.push({
      stage: "catalogue-bootstrap-read-search-create-edit-reconnect",
      tools: names,
      createOperationId: createId,
      finalSha256: hash(finalBytes),
    });
    // Exercise a new, disposable refusal once, then look up its original
    // receipt without opening the refused target again.
    diagnostics.step("READ_DIAGNOSTIC");
    const link = "diagnostic-link.md";
    await fs.symlink("note space 日本語.md", path.join(workspace, link));
    const refused = await peer.call(
      "computer_workspace_read",
      { workspaceId, relativePath: link },
      true,
    );
    assert.equal(refused.code, "WORKSPACE_PATH_REFUSED");
    assert.equal(typeof refused.requestId, "string");
    const diagnostic = await peer.call("computer_workspace_diagnostic_read", {
      requestId: refused.requestId as string,
      workspaceId,
      relativePath: link,
    });
    assert.deepEqual(object(diagnostic.data), {
      lookup: "found",
      subjectRequestId: refused.requestId,
      diagnostic: { stage: "target", reason: "link_not_supported" },
    });

    // Observe the original successful remove after an external replacement;
    // observation must never delete that replacement or the neighboring file.
    diagnostics.step("WORKSPACE_REMOVE");
    const removeTarget = "remove-once.md",
      removeText = "disposable removal fixture\n",
      removeId = randomUUID();
    const removeCreate = await peer.call("computer_workspace_write", {
      operationId: randomUUID(),
      workspaceId,
      relativePath: removeTarget,
      content: removeText,
      expectedSha256: null,
    });
    assert.equal(object(removeCreate.data).publication, "durable");
    const removed = await peer.call("computer_workspace_remove", {
      operationId: removeId,
      workspaceId,
      relativePath: removeTarget,
      expectedSha256: hash(removeText),
    });
    assert.equal(object(removed.data).phase, "completed");
    assert.equal(object(removed.data).publication, "durable");
    await assert.rejects(fs.lstat(path.join(workspace, removeTarget)), {
      code: "ENOENT",
    });
    await fs.writeFile(path.join(workspace, removeTarget), "replacement\n", {
      flag: "wx",
    });
    const removalObservation = await peer.call("computer_mutation_read", {
      operationId: removeId,
      workspaceId,
      relativePath: removeTarget,
    });
    assert.equal(object(removalObservation.data).phase, "completed");
    assert.equal(
      object(object(removalObservation.data).removeReceipt).beforeSHA256,
      hash(removeText),
    );
    assert.equal(
      await fs.readFile(path.join(workspace, removeTarget), "utf8"),
      "replacement\n",
    );
    assert.deepEqual(
      await fs.readFile(path.join(workspace, target)),
      finalBytes,
    );
    observations.push({ stage: "diagnostic-and-remove-original-observation" });
    diagnostics.step("ACCESS_WITHDRAWAL");
    const launchBytes = await fs.readFile(launchFile);
    await diagnostics.stage(
      "go-withdraw",
      BUDGETS.request,
      "HOST_WITHDRAW_UNKNOWN",
      // The host has no withdrawal of its own: Go stops the connector that
      // serves the folder and removes it.
      async () => {
        assert.equal(
          (await configuration.removeWorkspace(workspaceId)).ok,
          true,
        );
      },
    );
    // The adapter of the stopped connector ends by itself: nothing here has
    // ended its input.
    assert.equal(peer.child.stdin.writableEnded, false);
    const revoked = await diagnostics.stage(
      "mcp-revoked-terminal",
      BUDGETS.mcpCleanup,
      "MCP_CLEANUP_UNCONFIRMED",
      () => peer.terminal,
    );
    // Go asks its members to leave before it closes the connector, so an adapter
    // that heard the Stop, answered its calls and left ends with 0. It ends with
    // 1 where the connection was lost or it could not leave.
    expecting("ADAPTER_END_UNEXPECTED", () =>
      assert.deepEqual(revoked, { code: 0, signal: null }),
    );
    observations.push({
      stage: "current-authority-withdrawal",
      status: "connector-stopped",
    });
    await peer.close();
    // An adapter that is started again on the launch file of the connector that
    // is gone. Go removes that file, and without it the adapter ends in its
    // loader, which says nothing of the connector. So the very file is put back:
    // the adapter ends where nothing serves the address, and a listener of the
    // journey's own shows that it comes that far, once, and tries nothing else.
    const endsAtOnce = async (stage: string) => {
      const again = spawnPeer(mcp);
      await diagnostics.stage(
        stage,
        BUDGETS.initialize,
        "MCP_STARTUP_TERMINAL_UNKNOWN",
        () => again.requireStartupFailure(),
      );
      await again.close(1);
    };
    const refusedAtItsAddress = async (stage: string) => {
      const restored = await restoreLaunch(launchFile, launchBytes);
      try {
        expecting("RESTORED_LAUNCH_DIFFERS", () =>
          assert.equal(loadConnectorLaunch(launchFile).sha256, launchSha256),
        );
        await endsAtOnce(`${stage}-unserved`);
        const came = await restored.witness();
        await endsAtOnce(`${stage}-witnessed`);
        const reached = await came();
        expecting("ADAPTER_REACHED_NO_ADDRESS", () =>
          assert.deepEqual(reached, { connections: 1, hellos: 1 }),
        );
        return reached;
      } finally {
        await restored.remove();
      }
    };
    diagnostics.step("WITHDRAWN_CONNECTOR_REFUSAL");
    const left = async (name: string) =>
      fs.lstat(name).then(
        () => "kept",
        (error: NodeJS.ErrnoException) => {
          if (error.code === "ENOENT") return "removed";
          throw error;
        },
      );
    const withdrawn = {
      stage: "withdrawn-launch",
      launchFile: await left(launchFile),
      root: await left(path.dirname(launchFile)),
    };
    observations.push(withdrawn);
    // The Stop proved the tunnel's client gone, so Go keeps neither.
    expecting("LAUNCH_ROOT_KEPT", () =>
      assert.deepEqual(
        [withdrawn.launchFile, withdrawn.root],
        ["removed", "removed"],
      ),
    );
    // The core still runs.
    observations.push({
      stage: "withdrawn-connector-refused",
      reached: await refusedAtItsAddress("mcp-withdrawn"),
    });
    diagnostics.step("HOST_CLOSE");
    await closeHost();
    // One new connection to a known closed selected backend must fail. No tool
    // request/effect is submitted, and the legacy adapter cannot replace it.
    diagnostics.step("CLOSED_CORE_REFUSAL");
    const reached = await refusedAtItsAddress("mcp-closed-core");
    assert.equal(providerCalls, 0);
    observations.push({
      stage: "closed-backend-refused-no-fallback",
      reached,
      providerCalls,
    });
    passed = true;
  } catch (error) {
    primary = error;
    diagnostics.failed();
    input.report.journeyError = diagnosticCode(error);
  } finally {
    diagnostics.step("CLEANUP");
    // Persist the first failure before touching cleanup, even if a close hangs.
    input.report.cleanup = "pending";
    let cleanup: unknown;
    const cleanupFailures: string[] = [];
    const noteCleanup = (error: unknown) => {
      cleanup ??= error;
      diagnostics.failed();
      cleanupFailures.push(diagnosticCode(error));
      input.report.cleanupErrors = cleanupFailures;
    };
    try {
      await diagnostics.checkpoint("cleanup-before");
    } catch (error) {
      noteCleanup(error);
    }
    for (const peer of peers) {
      try {
        await peer.close();
      } catch (error) {
        noteCleanup(error);
      }
    }
    if (host && !hostClosed) {
      try {
        await closeHost();
      } catch (error) {
        noteCleanup(error);
      }
    }
    try {
      await seed?.close();
    } catch (error) {
      noteCleanup(error);
    }
    // Terminal events are retained by Peer independently of close validation.
    // Do not spend another timeout or call close again to obtain these facts.
    input.report.terminals = peers.map((peer) => ({
      pid: peer.child.pid,
      ...(peer.terminalFacts ?? { terminal: "unknown" }),
    }));
    input.report.hostClosed = hostClosed;
    input.report.cleanup = "retained";
    if (passed && !cleanup && hostClosed) {
      try {
        await diagnostics.stage(
          "fixture-remove",
          BUDGETS.mcpCleanup,
          "WITNESS_PHASE_UNKNOWN",
          async () => {
            const current = await fs.lstat(temporary, { bigint: true });
            assert.equal(current.dev, initialRoot.dev);
            assert.equal(current.ino, initialRoot.ino);
            if (socketRoot && socketIdentity) {
              // The core removes the connector's root once its client is proven
              // gone. One that it kept is still the very one it made, and only
              // this successful fixture removes it, after all exact waits.
              const selected = await fs
                .lstat(socketRoot, { bigint: true })
                .catch((error: NodeJS.ErrnoException) => {
                  if (error.code === "ENOENT") return undefined;
                  throw error;
                });
              if (selected) {
                assert.equal(selected.dev, socketIdentity.dev);
                assert.equal(selected.ino, socketIdentity.ino);
                await fs.rm(socketRoot, { recursive: true });
              }
            }
            await fs.rm(temporary, { recursive: true });
          },
        );
        input.report.cleanup = "confirmed";
      } catch (error) {
        noteCleanup(error);
      }
    }
    if (cleanup) input.report.cleanupError = diagnosticCode(cleanup);
    try {
      await save();
    } catch (error) {
      noteCleanup(error);
    }
    if (cleanup) input.report.cleanupError = diagnosticCode(cleanup);
    if (primary) throw primary;
    if (cleanup) throw cleanup;
  }
}
