import os from "node:os";
import path from "node:path";
import type { chmod, lstat, mkdtemp, realpath, rm } from "node:fs/promises";
import { describeTaskModels } from "../../../src/pkg/owner-config/contract";
import { FAROL_PROVIDER_ID } from "../../../src/pkg/model-route/contract";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type { AuthorityCommands } from "./authority";
import type { launchCodexAppServer } from "../provider/process";
import type { runCodexChatGptHostRoute } from "../provider/route";
import type { probeCodexHost } from "../provider/probe";
import {
  codexTaskRouteFailureCode,
  codexTaskRouteFailureRecord,
  codexTaskRouteRefusalRecord,
} from "../../../src/apps/desktop/codex-task-route-error";
import type {
  DiscoveryCandidate,
  discoverExecutables,
} from "../host/discovery";
import type { ProductConfigurationService } from "./product";
import type { runRouteBHostCheck } from "../runtime/check";
import type { ROUTE_B_MODEL, RouteBRuntime } from "../runtime/route";
import type { DesktopAdmission } from "../host/admission";
import { codexRefusal } from "../operations/codex";
import type { DesktopGoCore } from "../core/host";

// The retired live smoke command is refused at admission and never arrives.
export type HostConfigurationCommand = Exclude<
  Extract<ProductConfigurationCommand, { kind: `host.${string}` }>,
  { kind: "host.run-codex-smoke" }
>;

/** The commands that record a Codex host as it was just measured. */
export type CodexHostCommand = Extract<
  HostConfigurationCommand,
  {
    kind:
      | "host.select-codex"
      | "host.select-discovered-codex"
      | "host.verify-codex";
  }
>;

export type CodexAppServerClient = Awaited<
  ReturnType<typeof launchCodexAppServer>
>;

type Catalogue = Parameters<typeof describeTaskModels>[2];
// The shared proxy as these commands use it. The real class also satisfies the
// catalogue and handoff host interfaces.
export type CodexProxy = Readonly<{
  request(
    method: string,
    params: unknown,
    deadlineAt?: number,
  ): Promise<unknown>;
  modelCatalogueScope?(): string;
  close(): void;
  closeAndWait(): Promise<boolean>;
}>;

type HandoffGrant = Readonly<{
  workspaceId: string;
  writerRoot: string;
  writerIdentity: Readonly<{ device: string; inode: string }>;
  projectRoot: string;
  projectIdentity: Readonly<{ device: string; inode: string }>;
  gitCommonDirectory: string;
  execution: Readonly<{
    sandbox: "read-only" | "workspace-write";
    approvalPolicy: "untrusted" | "on-request";
  }>;
}>;

// Main owns the mutable state and the helper definitions. Everything here is a
// late getter or callback, bound to its real receiver at call time; the module
// copies no state and constructs no owner of its own.
export type ConfigurationHostPorts = Readonly<{
  configuration: () => ProductConfigurationService | null;
  desktopGoCore: () => DesktopGoCore | null;
  compiledGoCore: () => unknown;
  routeBRuntime: () => RouteBRuntime | null;
  hostCheckClients: Set<Pick<CodexAppServerClient, "close">>;
  buildIdentity: () => Readonly<{ buildId: string; version: string }>;
  desktopAdmission: Pick<DesktopAdmission, "occupied" | "reserveAdmitted">;
  authorityCommands: AuthorityCommands;
  connectorRunning: () => boolean;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  codexAgentOperationActive: () => boolean;
  selectedCodexExecutable: () => Promise<string | "cancelled" | "invalid">;
  e2eCodexExecutable: () => string | "invalid" | undefined;
  verifyCodexExecutable: (
    command: CodexHostCommand,
    executablePath: string,
    expectedDiscovery?: Readonly<{ canonicalPath: string; sha256: string }>,
  ) => Promise<ProductConfigurationResult>;
  reverifyDiscoveredCandidate: (
    kind: "codex" | "tunnel-client",
    requestedPath: string,
  ) => Promise<DiscoveryCandidate | "stale" | "declined">;
  discoverExecutables: typeof discoverExecutables;
  probeCodexHost: typeof probeCodexHost;
  statePaths: () => Readonly<{
    codexHostProbe: string;
  }>;
  chatGptTaskAdmissionReady: () => boolean;
  runRouteBHostCheck: typeof runRouteBHostCheck;
  runCodexChatGptHostRoute: typeof runCodexChatGptHostRoute;
  launchCodexAppServer: typeof launchCodexAppServer;
  codexHostRuntimeRoot: () => Promise<string>;
  codexHostProcessHomePath: () => Promise<string>;
  tempPath: () => string;
  ROUTE_B_MODEL: typeof ROUTE_B_MODEL;
  SharedCodexProxyHost: Readonly<{
    attach: (
      input: Readonly<{
        executablePath: string;
        executableSha256: string;
        socketPath: string;
        cwd: string;
        expectedCodexHome: string;
      }>,
    ) => Promise<CodexProxy>;
  }>;
  ReadCodexModelCatalogue: new (
    host: CodexProxy,
    now: () => number,
  ) => Readonly<{
    read: (
      options: Readonly<{ fresh: true; deadlineAt: number }>,
    ) => Promise<Catalogue>;
  }>;
  PhysicalCodexHandoffAuthority: new (
    grant: HandoffGrant,
  ) => Readonly<{ resolve: (workspaceId: string) => Promise<unknown> }>;
  exactProject: (
    host: CodexProxy,
    projectId: string,
    root: string,
  ) => Promise<boolean>;
  fileSystem: Readonly<{
    chmod: typeof chmod;
    lstat: typeof lstat;
    mkdtemp: typeof mkdtemp;
    realpath: typeof realpath;
    rm: typeof rm;
  }>;
  writeStderr: (text: string) => void;
}>;

export function createConfigurationHost(ports: ConfigurationHostPorts) {
  const {
    configuration,
    desktopGoCore,
    compiledGoCore,
    routeBRuntime,
    hostCheckClients,
    buildIdentity,
    desktopAdmission,
    authorityCommands,
    connectorRunning,
    configurationFailure,
    codexAgentOperationActive,
    selectedCodexExecutable,
    e2eCodexExecutable,
    verifyCodexExecutable,
    reverifyDiscoveredCandidate,
    discoverExecutables,
    probeCodexHost,
    statePaths,
    chatGptTaskAdmissionReady,
    runRouteBHostCheck,
    runCodexChatGptHostRoute,
    launchCodexAppServer,
    codexHostRuntimeRoot,
    codexHostProcessHomePath,
    tempPath,
    ROUTE_B_MODEL,
    SharedCodexProxyHost,
    ReadCodexModelCatalogue,
    PhysicalCodexHandoffAuthority,
    exactProject,
    fileSystem,
    writeStderr,
  } = ports;
  const { chmod, lstat, mkdtemp, realpath, rm } = fileSystem;

  // Go refuses a host that would change under an Agent or a running connector,
  // as it is written. Asked here first, so that no picker or probe is opened for
  // a command that would be refused.
  function hostRefusal(): ProductConfigurationResult | null {
    if (codexAgentOperationActive())
      return configurationFailure("CODEX_HOST_TASK_IN_PROGRESS");
    return connectorRunning()
      ? configurationFailure("CONNECTOR_STOP_REQUIRED")
      : null;
  }

  // Main retains parsed-command admission, the retired-model refusal of the
  // smoke check, and its settings-availability guard.
  async function configureAdmittedHost(
    command: HostConfigurationCommand,
  ): Promise<ProductConfigurationResult> {
    switch (command.kind) {
      case "host.select-codex": {
        const refused = hostRefusal();
        if (refused) return refused;
        const selected = await selectedCodexExecutable();
        if (selected === "cancelled") {
          return configurationFailure("CODEX_HOST_PICKER_CANCELLED");
        }
        if (selected === "invalid") {
          return configurationFailure("CODEX_HOST_SELECTION_INVALID");
        }
        return verifyCodexExecutable(command, selected);
      }
      case "host.discover-codex": {
        try {
          // Discovery is read-only. The owner selects a candidate explicitly
          // before verification can change the host or Computer authority.
          // E2E discovery never scans the owner's installed Codex binaries.
          const testExecutable = e2eCodexExecutable();
          if (testExecutable === "invalid") {
            return configurationFailure("CODEX_HOST_SELECTION_INVALID");
          }
          const discovered =
            testExecutable === undefined
              ? await discoverExecutables("codex", desktopGoCore())
              : { candidates: [], searched: [], incomplete: undefined };
          return ProductConfigurationResultSchema.parse({
            ok: true,
            snapshot: configuration()!.snapshot(),
            evidence: {
              kind: "host.codex-discovery",
              candidates: discovered.candidates,
              searched: discovered.searched,
              ...(discovered.incomplete ? { incomplete: true } : {}),
            },
          });
        } catch {
          return configurationFailure("CODEX_HOST_DISCOVERY_FAILED");
        }
      }
      case "host.select-discovered-codex": {
        const refused = hostRefusal();
        if (refused) return refused;
        // A search that could not be completed offers no candidate.
        const candidate = await reverifyDiscoveredCandidate(
          "codex",
          command.path,
        ).catch(() => null);
        if (!candidate) {
          return configurationFailure("CODEX_HOST_DISCOVERY_FAILED");
        }
        if (candidate === "stale") {
          return configurationFailure("CODEX_HOST_DISCOVERY_CANDIDATE_STALE");
        }
        if (candidate === "declined") {
          return configurationFailure("CODEX_HOST_PICKER_CANCELLED");
        }
        if (!candidate.sha256) {
          return configurationFailure("CODEX_HOST_DISCOVERY_CANDIDATE_STALE");
        }
        return verifyCodexExecutable(command, candidate.path, {
          canonicalPath: candidate.path,
          sha256: candidate.sha256,
        });
      }
      case "host.verify-codex": {
        const refused = hostRefusal();
        if (refused) return refused;
        const snapshot = configuration()!.snapshot();
        if (
          snapshot.status !== "ready" ||
          !snapshot.settings.nativeHosts.codex
        ) {
          return configurationFailure("CODEX_HOST_NOT_CONFIGURED");
        }
        return verifyCodexExecutable(
          command,
          snapshot.settings.nativeHosts.codex.executablePath,
        );
      }
      case "host.refresh-codex-task-models": {
        if (
          desktopAdmission.occupied("codex-host-task") ||
          codexAgentOperationActive()
        )
          return configurationFailure("CODEX_HOST_TASK_IN_PROGRESS");
        const snapshot = configuration()!.snapshot();
        if (snapshot.status !== "ready")
          return configurationFailure("SETTINGS_UNAVAILABLE");
        const settings = snapshot.settings;
        const selected = settings.nativeHosts.codex;
        const route = settings.nativeHosts.taskRoute;
        if (
          !selected?.localVerification ||
          !route ||
          route.expiresAt <= Date.now() ||
          route.hostGeneration !== settings.nativeHosts.generation ||
          route.computerGeneration !== settings.computer.generation
        )
          return configurationFailure("CODEX_TASK_ROUTE_UNAVAILABLE");
        const codexAdmission =
          desktopAdmission.reserveAdmitted("codex-host-task");
        let proxy: CodexProxy | null = null;
        let scratch: string | null = null;
        let result: Catalogue = {
          status: "unavailable",
          code: "TASK_MODEL_CATALOG_UNAVAILABLE",
        };
        let cleaned = true;
        try {
          const refused = await codexAdmission.refusal();
          if (refused) return configurationFailure(refused);
          scratch = await realpath(
            await mkdtemp(path.join(os.tmpdir(), "farol-model-catalogue-")),
          );
          await chmod(scratch, 0o700);
          proxy = await SharedCodexProxyHost.attach({
            executablePath: selected.executablePath,
            executableSha256: selected.executableSha256,
            socketPath: route.socketPath,
            cwd: scratch,
            expectedCodexHome: route.expectedCodexHome,
          });
          result = await new ReadCodexModelCatalogue(proxy, Date.now).read({
            fresh: true,
            deadlineAt: route.expiresAt,
          });
        } catch (error) {
          if (
            error instanceof Error &&
            error.message === "CODEX_PROXY_CLEANUP_UNVERIFIED"
          )
            cleaned = false;
          result = {
            status: "unavailable",
            code: "TASK_MODEL_CATALOG_UNAVAILABLE",
          };
        } finally {
          if (proxy) cleaned = await proxy.closeAndWait().catch(() => false);
          if (scratch && cleaned)
            await rm(scratch, { recursive: true, force: true }).catch(() => {
              cleaned = false;
            });
          codexAdmission.release();
        }
        const current = configuration()!.snapshot();
        if (
          !cleaned ||
          current.status !== "ready" ||
          current.settings.revision !== settings.revision ||
          route.expiresAt <= Date.now()
        )
          result = {
            status: "unavailable",
            code: "TASK_MODEL_CATALOG_CHANGED",
          };
        const core = desktopGoCore();
        let view;
        if (compiledGoCore() === null) {
          // Explicit controller compatibility only. A selected Go error never
          // invokes this legacy policy implementation.
          view = describeTaskModels(
            current.status === "ready" ? current.settings.tasks : undefined,
            "codex",
            result,
          );
        } else {
          if (!core)
            return configurationFailure("CODEX_TASK_ROUTE_UNAVAILABLE");
          try {
            view = await core.describeTaskModels(
              current.status === "ready"
                ? current.settings.revision
                : settings.revision,
              current.status === "ready" ? current.settings.tasks : undefined,
              "codex",
              result,
            );
          } catch {
            return configurationFailure("CODEX_TASK_ROUTE_UNAVAILABLE");
          }
          const latest = configuration()!.snapshot();
          if (
            desktopGoCore() !== core ||
            route.expiresAt <= Date.now() ||
            latest.status !== current.status ||
            (latest.status === "ready" &&
              current.status === "ready" &&
              latest.settings.revision !== current.settings.revision)
          )
            return configurationFailure("CODEX_TASK_ROUTE_REFUSED");
        }
        return ProductConfigurationResultSchema.parse({
          ok: true,
          snapshot: current,
          evidence: {
            kind: "host.task-models",
            view,
          },
        });
      }
      case "host.configure-codex-tasks": {
        const refuseRoute = (
          phase: Parameters<typeof codexTaskRouteRefusalRecord>[0],
        ) => {
          writeStderr(
            `farol-codex-task-route ${codexTaskRouteRefusalRecord(phase)}\n`,
          );
          return configurationFailure("CODEX_TASK_ROUTE_REFUSED");
        };
        if (
          desktopAdmission.occupied("codex-host-task") ||
          codexAgentOperationActive()
        ) {
          return configurationFailure("CODEX_HOST_TASK_IN_PROGRESS");
        }
        const snapshot = configuration()!.snapshot();
        if (snapshot.status !== "ready") {
          return configurationFailure("SETTINGS_UNAVAILABLE");
        }
        const settings = snapshot.settings;
        const resolvedModel = await configuration()!.resolveTaskModel({
          harness: "codex",
        });
        const afterModel = configuration()!.snapshot();
        if (
          resolvedModel.status !== "ready" ||
          afterModel.status !== "ready" ||
          afterModel.settings.revision !== settings.revision
        ) {
          return refuseRoute("model_policy");
        }
        const selected = settings.nativeHosts.codex;
        const workspace = settings.computer.workspaces.find(
          (entry) => entry.workspaceId === command.workspaceId,
        );
        if (!selected?.localVerification) {
          return configurationFailure("CODEX_HOST_NOT_CONFIGURED");
        }
        if (
          !workspace?.rootIdentity ||
          !workspace.gitMetadata ||
          settings.setup.computer.verified?.workspaceId !==
            command.workspaceId ||
          settings.setup.computer.verified.configRevision !==
            settings.computer.generation ||
          (command.sandbox === "workspace-write" &&
            workspace.access !== "write")
        ) {
          return refuseRoute("workspace_identity");
        }
        // Go policy awaited above. Claim the host lane synchronously so a later
        // reply cannot enter alongside an admitted setup or a newly active Agent.
        if (
          desktopAdmission.occupied("codex-host-task") ||
          codexAgentOperationActive()
        )
          return configurationFailure("CODEX_HOST_TASK_IN_PROGRESS");
        const codexAdmission =
          desktopAdmission.reserveAdmitted("codex-host-task");
        let proxy: CodexProxy | null = null;
        let scratch: string | null = null;
        try {
          const refused = await codexAdmission.refusal();
          if (refused) return configurationFailure(refused);
          const projectStat = await lstat(command.projectRoot, {
            bigint: true,
          });
          if (
            !projectStat.isDirectory() ||
            projectStat.isSymbolicLink() ||
            (await realpath(command.projectRoot)) !== command.projectRoot
          ) {
            return refuseRoute("project_root");
          }
          // Path-bound approval: freeze the writer folder's live identity now;
          // the saved pair is diagnostic and goes stale when a reboot renumbers
          // the volume. Every later admission re-measures against this witness.
          const writerStat = await lstat(workspace.root, { bigint: true });
          if (
            !writerStat.isDirectory() ||
            writerStat.isSymbolicLink() ||
            (await realpath(workspace.root)) !== workspace.root
          ) {
            return refuseRoute("workspace_identity");
          }
          const authority = new PhysicalCodexHandoffAuthority({
            workspaceId: command.workspaceId,
            writerRoot: workspace.root,
            writerIdentity: {
              device: String(writerStat.dev),
              inode: String(writerStat.ino),
            },
            projectRoot: command.projectRoot,
            projectIdentity: {
              device: String(projectStat.dev),
              inode: String(projectStat.ino),
            },
            gitCommonDirectory: workspace.gitMetadata.commonDirectory,
            execution: {
              sandbox: command.sandbox,
              approvalPolicy: command.approvalPolicy,
            },
          });
          if (!(await authority.resolve(command.workspaceId))) {
            return refuseRoute("git_identity");
          }
          scratch = await realpath(
            await mkdtemp(
              path.join(os.tmpdir(), "farol-codex-task-selection-"),
            ),
          );
          await chmod(scratch, 0o700);
          proxy = await SharedCodexProxyHost.attach({
            executablePath: selected.executablePath,
            executableSha256: selected.executableSha256,
            socketPath: command.socketPath,
            cwd: scratch,
            expectedCodexHome: command.expectedCodexHome,
          });
          if (
            !(await exactProject(proxy, command.projectId, command.projectRoot))
          ) {
            return refuseRoute("project_catalogue");
          }
          if (command.observeThreadId) {
            const response = await proxy.request("thread/read", {
              threadId: command.observeThreadId,
              includeTurns: false,
            });
            const thread =
              response &&
              typeof response === "object" &&
              !Array.isArray(response)
                ? (response as { thread?: unknown }).thread
                : null;
            if (
              !thread ||
              typeof thread !== "object" ||
              Array.isArray(thread) ||
              (thread as { id?: unknown }).id !== command.observeThreadId ||
              (thread as { projectId?: unknown }).projectId !==
                command.projectId ||
              (thread as { cwd?: unknown }).cwd !== workspace.root ||
              !(await authority.resolve(command.workspaceId))
            )
              return configurationFailure("CODEX_TASK_OBSERVATION_REFUSED");
          }
          // The proxy and catalogue queries take time; save the route only if
          // the writer folder is still the one measured at setup.
          const writerNow = await lstat(workspace.root, { bigint: true }).catch(
            () => null,
          );
          if (
            writerNow === null ||
            !writerNow.isDirectory() ||
            writerNow.isSymbolicLink() ||
            writerNow.dev !== writerStat.dev ||
            writerNow.ino !== writerStat.ino ||
            (await realpath(workspace.root).catch(() => null)) !==
              workspace.root
          )
            return refuseRoute("workspace_identity");
          const approvedAt = new Date().toISOString();
          return await authorityCommands.change(
            command,
            "codexRoute",
            {
              transport: "codex-shared-proxy/v1",
              socketPath: command.socketPath,
              expectedCodexHome: command.expectedCodexHome,
              workspaceId: command.workspaceId,
              projectId: command.projectId,
              ...(command.observeThreadId === undefined
                ? {}
                : { observeThreadId: command.observeThreadId }),
              ...(command.observeTurnId === undefined
                ? {}
                : { observeTurnId: command.observeTurnId }),
              projectRoot: command.projectRoot,
              projectIdentity: {
                device: String(projectStat.dev),
                inode: String(projectStat.ino),
              },
              writerIdentity: {
                device: String(writerStat.dev),
                inode: String(writerStat.ino),
              },
              gitCommonDirectory: workspace.gitMetadata.commonDirectory,
              execution: {
                sandbox: command.sandbox,
                approvalPolicy: command.approvalPolicy,
              },
              harness: "codex",
              computerGeneration: settings.computer.generation,
              hostGeneration: settings.nativeHosts.generation,
              approvedAt,
              expiresAt: Date.parse(approvedAt) + 12 * 60 * 60 * 1_000,
            },
            settings.revision,
          );
        } catch (error) {
          writeStderr(
            `farol-codex-task-route ${codexTaskRouteFailureRecord(error)}\n`,
          );
          return configurationFailure(codexTaskRouteFailureCode(error));
        } finally {
          proxy?.close();
          if (scratch) {
            await rm(scratch, { recursive: true, force: true }).catch(
              () => undefined,
            );
          }
          codexAdmission.release();
        }
      }
      case "host.clear-codex-tasks":
        if (desktopAdmission.occupied("codex-host-task")) {
          return configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS");
        }
        return authorityCommands.change(command, "clearCodexRoute", {});
      case "host.run-route-b-check": {
        if (
          desktopAdmission.occupied("codex-host-task") ||
          codexAgentOperationActive()
        ) {
          return configurationFailure("CODEX_HOST_TASK_IN_PROGRESS");
        }
        const snapshot = configuration()!.snapshot();
        if (snapshot.status !== "ready") {
          return configurationFailure("SETTINGS_UNAVAILABLE");
        }
        const selected = snapshot.settings.nativeHosts.codex;
        if (!selected) return configurationFailure("CODEX_HOST_NOT_CONFIGURED");
        const codexAdmission =
          desktopAdmission.reserveAdmitted("codex-host-task");
        // The check closes its host itself; quit reaches it meanwhile.
        const routeBCheckClients: CodexAppServerClient[] = [];
        try {
          const refused = await codexAdmission.refusal();
          if (refused) return configurationFailure(refused);
          const probe = await probeCodexHost({
            executablePath: selected.executablePath,
            scratchRoot: statePaths().codexHostProbe,
          }).catch((error: unknown) => ({ failed: codexRefusal(error) }));
          if (
            "failed" in probe ||
            probe.executableSha256 !== selected.executableSha256 ||
            probe.schemaSha256 !== selected.schemaSha256 ||
            probe.version !== selected.version ||
            probe.protocol !== selected.protocol
          ) {
            const refusal = "failed" in probe ? probe.failed : null;
            const invalidated = refusal
              ? await configuration()!.recordCodexHostFailure(
                  "unsupported",
                  refusal.version,
                )
              : await configuration()!.recordCodexHostFailure("unreachable");
            if (!invalidated.ok) {
              return ProductConfigurationResultSchema.parse(invalidated);
            }
            return configurationFailure("CODEX_HOST_RECHECK_REQUIRED");
          }
          if (!chatGptTaskAdmissionReady()) {
            return configurationFailure("CHATGPT_CONNECTION_NOT_VERIFIED");
          }
          const checkRouteB = routeBRuntime();
          if (!checkRouteB) return configurationFailure("ROUTE_B_UNAVAILABLE");
          const endpoint = checkRouteB.endpoint;
          const toolCallsBefore = checkRouteB.provider.diagnostics().toolCalls;
          const checked = await runRouteBHostCheck(
            {
              executablePath: selected.executablePath,
              runtimeRoot: await codexHostRuntimeRoot(),
              homePath: await codexHostProcessHomePath(),
              tempPath: tempPath(),
              clientVersion: buildIdentity().version,
              endpoint,
            },
            {
              launch: async (input) => {
                const client = await launchCodexAppServer(input);
                hostCheckClients.add(client);
                routeBCheckClients.push(client);
                return client;
              },
              route: (client, input) => runCodexChatGptHostRoute(client, input),
            },
          );
          if (checked.status === "failed") {
            return configurationFailure("ROUTE_B_HOST_START_FAILED");
          }
          if (checked.status === "outcome_unknown") {
            return configurationFailure("ROUTE_B_OUTCOME_UNKNOWN");
          }
          if (
            checkRouteB.provider.diagnostics().toolCalls !== toolCallsBefore
          ) {
            return configurationFailure("ROUTE_B_CHECK_TOOL_USED");
          }
          return ProductConfigurationResultSchema.parse({
            ok: true,
            snapshot: configuration()!.snapshot(),
            evidence: {
              kind: "host.route-b",
              provider: FAROL_PROVIDER_ID,
              model: ROUTE_B_MODEL,
              deltaCount: checked.deltaCount,
              observedCharacters: checked.observedCharacters,
            },
          });
        } finally {
          for (const client of routeBCheckClients)
            hostCheckClients.delete(client);
          codexAdmission.release();
        }
      }
      case "host.remove-codex":
        const refused = hostRefusal();
        if (refused) return refused;
        return authorityCommands.change(command, "clearCodexHost", {});
    }
  }

  return Object.freeze({ configureAdmittedHost });
}
