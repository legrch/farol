import { app, dialog, ipcMain, nativeImage } from "electron";
import os from "node:os";
import { probeCodexHost } from "../provider/probe";
import {
  WORKSPACE_EDIT_ACK_HOLD_ENV,
  WORKSPACE_EDIT_ACK_HOLD_INVALID,
  e2eBudget,
} from "../configuration/fault";
import {
  foreignAcknowledgementCount,
  waitForInstanceAcknowledgement,
  writeInstanceAcknowledgement,
} from "../host/peer";
import type { SecureMcpConnectorRuntime } from "../connector/remote";
import { InstalledUpdateCommandSchema } from "../../../src/modules/release/contract/installed";
import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import { signInOutcomeRecorder } from "../chat/outcome";
import { readChatHistoryView } from "../chat/history";
import { createCoreReporters } from "../core/report";
import { createContextFixture } from "../dev/fixture";
import { createExecutableHost } from "../host/executable";
import { createInstance } from "../host/instance";
import { chatGptRouteDisposal, runtimeStop } from "../host/stop";
import { assembleModelHost } from "../model/assembly";
import { readRetiredRepliesView } from "../chat/retired";
import { createRuntimeStatus } from "../runtime/status";
import { runSelfTestCommand } from "../window/diagnostic";
import { controlSchema } from "../shell/control";
import { createIpc } from "../shell/ipc";
import { UPDATES_PANEL_SIZE } from "../updates-panel";
import type { DesktopBase } from "./base";
import type { ChatStep } from "./chat";
import type { NavigationStep } from "./navigation";
import type { ServiceStep } from "./services";
import type { ShellStep } from "./shell";
import type { TaskStep } from "./tasks";
import type { ViewStep } from "./views";

// What the running host answers with: the renderer's status and IPC table, the
// model route readers, executable selection, the second-instance owner and the
// synchronous stop.

export type StatusStepPorts = Readonly<{
  credentialRecovery: () => ReturnType<
    Parameters<typeof createRuntimeStatus>[0]["credentialRecovery"]
  >;
  configureProduct: Parameters<typeof createIpc>[0]["configureProduct"];
}>;

export function composeStatus(
  base: DesktopBase,
  done: TaskStep &
    ShellStep &
    ServiceStep &
    NavigationStep &
    ChatStep &
    ViewStep,
  later: StatusStepPorts,
) {
  const { cells, parts, directory } = base;
  const {
    buildIdentity,
    buildEnvironment,
    runtimeEnvironment,
    activeDesktopIdentity,
    statePaths,
    demoMode,
    legacySetupTestMode,
    windowMode,
    expectedTasks,
    launchIdentity,
    instanceRequest,
  } = base.environment;
  const { connectorHost } = done;

  // The bootstrap's credentialRecovery read never constructs the connector owner:
  // nothing is retained before it exists.
  function runtimeStatus() {
    return (runtimeStatusCache ??= createRuntimeStatus({
      runtime: cells.run.ready.get,
      runtimeState: cells.run.state.get,
      runtimeError: cells.run.error.get,
      window: cells.view.window.get,
      desktopGoCore: cells.desk.goCore.get,
      configuration: cells.desk.configuration.get,
      selectedTaskId: cells.surface.selectedTaskId.get,
      chatGptRoute: cells.chat.route.get,
      liveTaskRoutes: done.liveTaskRoutes,
      recoverableChatGptTask: cells.recovery.task.get,
      chatGptSignInOutcome: cells.signIn.outcome.get,
      chatGptSignInBlocked: done.chatGptSignInBlocked,
      nativeImage,
      fetch: (input, init) => fetch(input, init),
      directory,
      env: process.env,
      versions: process.versions,
      productName: base.productName,
      bundleId: base.bundleId,
      activeDesktopIdentity,
      buildIdentity,
      demoMode,
      legacySetupTestMode,
      compiledGoCore: base.declarations.compiledGoCore,
      WORKSPACE_EDIT_ACK_HOLD_ENV,
      WORKSPACE_EDIT_ACK_HOLD_INVALID,
      e2eBudget,
      productTasksState: done.productTasksState,
      currentConnectionStatus: connectorHost.currentConnectionStatus,
      chatGptConversationState: done.chatGptConversationState,
      productAgentCapabilityAvailable: done.productAgentCapabilityAvailable,
      currentWindowState: done.currentWindowState,
      credentialRecovery: later.credentialRecovery,
    }));
  }
  let runtimeStatusCache: ReturnType<typeof createRuntimeStatus> | null = null;

  function runtimeBase(): string | null {
    return runtimeStatus().runtimeBase();
  }

  function bootstrap() {
    return runtimeStatus().bootstrap();
  }

  function publishRuntimeStatus(): void {
    runtimeStatus().publishRuntimeStatus();
  }

  function brandImage() {
    return runtimeStatus().desktopBrandImage();
  }

  function runtimeJson(
    pathname: string,
    method = "GET",
    body?: unknown,
  ): Promise<unknown> {
    return runtimeStatus().runtimeJson(pathname, method, body);
  }

  // What happens when the sign-in surface reports its outcome lives in
  // apps/desktop/chat/outcome.ts; the recorder reads each owner when it runs.
  const recordChatGptSignInOutcome = signInOutcomeRecorder({
    configuration: cells.desk.configuration.get,
    chatGptPartition: activeDesktopIdentity.chatGptPartition,
    buildId: buildIdentity.buildId,
    runtimeEnvironment,
    setupOpen: cells.surface.setupOpen.get,
    section: cells.surface.section.get,
    publishShellAction: done.publishShellAction,
  });

  // The model route's readers and the Codex host path helpers are assembled in
  // apps/desktop/model/assembly.ts. The three host paths also serve the
  // connector and product-agent code.
  const modelHost = assembleModelHost({
    env: process.env,
    app,
    dialog,
    os,
    window: cells.view.window.get,
    configuration: cells.desk.configuration.get,
    modelLifecycle: cells.desk.modelLifecycle.get,
    statePaths,
    buildIdentity,
    buildEnvironment,
    activeDesktopIdentity,
  });

  async function codexHostRuntimeRoot(): Promise<string> {
    return modelHost.codexHostRuntimeRoot();
  }

  async function codexHostHomeOption(): Promise<
    Readonly<{ codexHomePath?: string }>
  > {
    return modelHost.codexHostHomeOption();
  }

  async function codexHostProcessHomePath(): Promise<string> {
    return modelHost.codexHostProcessHomePath();
  }

  // The Codex and tunnel-client selection and verification live in
  // apps/desktop/host/executable.ts; these wrappers keep the names every
  // consumer already calls.
  function e2eCodexExecutable(): string | "invalid" | undefined {
    return executableHost().e2eCodexExecutable();
  }

  function selectedCodexExecutable(): Promise<
    string | "cancelled" | "invalid"
  > {
    return executableHost().selectedCodexExecutable();
  }

  function verifyCodexExecutable(
    executablePath: string,
    expectedDiscovery?: Readonly<{ canonicalPath: string; sha256: string }>,
  ): Promise<ProductConfigurationResult> {
    return executableHost().verifyCodexExecutable(
      executablePath,
      expectedDiscovery,
    );
  }

  function e2eTunnelClientExecutable(): string | "invalid" | undefined {
    return executableHost().e2eTunnelClientExecutable();
  }

  function selectedTunnelClientExecutable(): Promise<
    string | "cancelled" | "invalid"
  > {
    return executableHost().selectedTunnelClientExecutable();
  }

  function verifyTunnelClientExecutable(
    executablePath: string,
    expectedDiscovery?: Readonly<{ canonicalPath: string; sha256: string }>,
  ): Promise<ProductConfigurationResult> {
    return executableHost().verifyTunnelClientExecutable(
      executablePath,
      expectedDiscovery,
    );
  }

  const { reportQualificationObservation, reportOwnedBackendLifecycle } =
    createCoreReporters({
      runtimeEnvironment,
      buildIdentity,
      operationsStore: done.operationsStore,
    });

  // Go asks the picked file; without its runtime nothing is run and the host
  // answers that the probe failed.
  const probeTunnelClient: SecureMcpConnectorRuntime["probe"] = (input) =>
    cells.connector.runtime.get()?.probe(input) ??
    Promise.reject(new Error("connector_runtime_unavailable"));

  function executableHost() {
    return (executableHostCache ??= createExecutableHost({
      configuration: cells.desk.configuration.get,
      secureMcpConnectorRuntime: cells.connector.runtime.get,
      window: cells.view.window.get,
      showOpenDialog: (owner, options) => dialog.showOpenDialog(owner, options),
      statePaths,
      buildIdentity,
      directory,
      configurationFailure: base.configurationFailure,
      probeCodexHost,
      probeTunnelClient,
      env: process.env,
    }));
  }
  let executableHostCache: ReturnType<typeof createExecutableHost> | null =
    null;

  function contextFixture() {
    return (contextFixtureCache ??= createContextFixture({
      env: process.env,
      demoMode,
      taskOwner: done.taskOwner,
      contextHost: done.contextHost,
      contextBinding: done.contextBinding,
      contextModel: base.contextModel,
      buildHostCompactionHandoff: parts.buildHostCompactionHandoff,
    }));
  }
  let contextFixtureCache: ReturnType<typeof createContextFixture> | null =
    null;

  function runContextFixtureControl(
    taskId: string,
    action: "compact-context-fixture" | "confirm-context-fixture",
  ): Promise<unknown> {
    return contextFixture().runContextFixtureControl(taskId, action);
  }

  function installIpc(): void {
    createIpc({
      ipcMain,
      window: cells.view.window.get,
      updatesPanel: done.updatesPanel,
      installedUpdates: done.installedUpdates,
      desktopAdmission: done.desktopAdmission,
      windowMode,
      UPDATES_PANEL_SIZE,
      selectedVisibleTestPlacement: done.selectedVisibleTestPlacement,
      configuration: cells.desk.configuration.get,
      operationsStore: done.operationsStore,
      startupConnectionChecking: cells.connector.startupChecking.get,
      connectionAdmissionInProgress:
        connectorHost.connectionAdmissionInProgress,
      runSelfTestCommand,
      desktopGoCore: cells.desk.goCore.get,
      installedUpdateCommandSchema: InstalledUpdateCommandSchema,
      bootstrap,
      runtimeJson,
      configureProduct: later.configureProduct,
      configurationFailure: base.configurationFailure,
      readChatHistoryView,
      readRetiredRepliesView,
      runProductTaskCommand: done.runProductTaskCommand,
      taskFailure: done.taskFailure,
      setNavigationShortcuts: cells.surface.navigationShortcuts.set,
      installApplicationMenu: done.installApplicationMenu,
      controlSchema,
      runContextFixtureControl,
      expectedTasks,
      runtime: cells.run.ready.get,
      taskSurfaceFailures: cells.views.taskSurfaceFailures,
      pendingComputer: cells.views.pendingComputer,
      section: cells.surface.section.get,
      setupOpen: cells.surface.setupOpen.get,
      shellOverlay: cells.surface.overlay.get,
      selectedTaskId: cells.surface.selectedTaskId.get,
      chatGptRoute: cells.chat.route.get,
      liveTaskRoutes: done.liveTaskRoutes,
      applyRendererLayout: done.applyRendererLayout,
    }).install();
  }

  function instance() {
    return (instanceCache ??= createInstance({
      app,
      stderr: process.stderr,
      desktopAdmission: done.desktopAdmission,
      launchIdentity,
      instanceRequest,
      primaryStartup: done.primaryStartup,
      runtimeStopping: cells.run.stopping.get,
      runtimeState: cells.run.state.get,
      window: cells.view.window.get,
      taskViewKinds: cells.views.taskViewKinds,
      expectedTasks,
      ensureWindow: done.ensureWindow,
      recoverWindowOpenFailure: done.recoverWindowOpenFailure,
      writeInstanceAcknowledgement,
      waitForInstanceAcknowledgement,
      foreignAcknowledgementCount,
    }));
  }
  let instanceCache: ReturnType<typeof createInstance> | null = null;

  const stopRuntime = runtimeStop({
    setStopping: cells.run.stopping.set,
    stopStreams: done.stopStreams,
    pendingComputer: cells.views.pendingComputer,
    taskSurfaceFailures: cells.views.taskSurfaceFailures,
    owned: cells.run.owned,
  });
  const disposeChatGptRoutes = chatGptRouteDisposal(
    done.managedChatGptRoutes,
    done.liveTaskRoutes,
  );

  return {
    runtimeBase,
    publishRuntimeStatus,
    brandImage,
    recordChatGptSignInOutcome,
    modelHost,
    codexHostRuntimeRoot,
    codexHostHomeOption,
    codexHostProcessHomePath,
    e2eCodexExecutable,
    selectedCodexExecutable,
    verifyCodexExecutable,
    e2eTunnelClientExecutable,
    selectedTunnelClientExecutable,
    verifyTunnelClientExecutable,
    reportQualificationObservation,
    reportOwnedBackendLifecycle,
    installIpc,
    instance,
    stopRuntime,
    disposeChatGptRoutes,
  };
}

export type StatusStep = ReturnType<typeof composeStatus>;
