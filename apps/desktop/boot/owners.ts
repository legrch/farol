import { app } from "electron";
import { realpathSync } from "node:fs";
import { runDesktopStartupBoundary } from "../host/reason";
import { FarolModelLifecycle } from "../../../src/apps/desktop/farol-model-lifecycle";
import {
  routeBModelCompactionHandler,
  routeBModelTurnHandler,
} from "../../../src/apps/desktop/farol-model-endpoint";
import { FAROL_MODEL_ENABLED } from "../host/features";
import { PrivateProductAgentStore } from "../task/inputs";
import type { ProductConfigurationService } from "../configuration/product";
import { ROUTE_B_MODEL } from "../runtime/route";
import { SecureMcpConnectorRuntime } from "../connector/remote";
import { channels } from "../../../src/pkg/ipc/channels";
import { selectChatGptHome } from "../chat/home";
import { chatStartupProfile, readySettings } from "../chat/profile";
import { createCoreBrowser } from "../core/browser";
import { launchGoCore } from "../core/launch";
import { connectGoSettings, type GoSettingsPorts } from "../core/settings";
import { startGoCore, type GoCoreStartPorts } from "../core/start";
import { GoChatBrowserDriver } from "../browser/chat";
import { createDesktopChatBrowser } from "../chat/host";
import { startDesktopGoCore, type DesktopGoCore } from "../core/host";
import { captureChatStartupProfile } from "../chat/startup";
import { noticeInterruptedCommand } from "../operations/interrupted";
import { recordedCompaction, recordedModelTurn } from "../operations/turn";
import { openModelEndpoint } from "../runtime/endpoint";
import type { DesktopBase } from "./base";
import type { DesktopSteps } from "./steps";
import type { Admission } from "./steps";

// The owners startup builds over ready settings: the chat home and profile, the
// Go core, the connector's stores and the model endpoint.

/**
 * Starts the engine over the profile and the state of this launch, the first
 * time and, with `watch`, in place of a lost one. Null where Quit gave it up.
 */
export function startEngine(
  base: DesktopBase,
  done: DesktopSteps,
  admission: Admission,
  settings: GoCoreStartPorts["settings"],
  watch?: GoCoreStartPorts["watch"],
): Promise<DesktopGoCore | null> {
  const { cells, directory, declarations } = base;
  const {
    buildIdentity,
    runtimeEnvironment,
    activeDesktopIdentity,
    displayProductName,
  } = base.environment;
  const { stateRoot, freshStartup, previousHostAdmissionReady } = admission;
  return startGoCore({
    startDesktopGoCore,
    abandon: done.desktopAdmission.quitSignal,
    operationsStore: done.operationsStore,
    compiledArtifact: declarations.compiledGoCore,
    compiledResources: declarations.compiledGoResources,
    compiledShell: declarations.compiledGoShell,
    runtimeEnvironment,
    directory,
    executablePath: () => process.execPath,
    realpathSync,
    freshStartup: () => freshStartup,
    previousHostAdmissionReady,
    buildIdentity,
    installedUpdates: done.installedUpdates,
    stateRoot,
    home: () => app.getPath("home"),
    reading: done.startupReading,
    settings,
    reportOwnedBackendLifecycle: done.reportOwnedBackendLifecycle,
    watch,
    reportQualificationObservation: done.reportQualificationObservation,
    browser: createCoreBrowser({
      createBrowser: createDesktopChatBrowser,
      createDriver: (dependencies) => new GoChatBrowserDriver(dependencies),
      partition: activeDesktopIdentity.chatGptPartition,
      operationsStore: done.operationsStore,
      startupProfile: cells.chat.startupProfile.get,
      homeUrl: cells.chat.homeUrl.get,
      e2eOrigin: cells.chat.e2eOrigin.get,
      createRoute: done.createManagedChatGptRoute,
      displayProductName,
    }),
  });
}

/** Asked of each engine: a shell command an earlier one left under way. */
export function noticeInterrupted(
  base: DesktopBase,
  done: DesktopSteps,
): Promise<void> {
  return noticeInterruptedCommand({
    core: base.cells.desk.goCore.get,
    operationsStore: done.operationsStore,
    archivedShell: () =>
      done.connectorHost.lifetime.hasInterruptedShellHistory(),
    warn: (message) => console.warn(message),
  });
}

export function settingsPorts(
  base: DesktopBase,
  done: DesktopSteps,
): GoSettingsPorts {
  return {
    configuration: base.cells.desk.configuration.get,
    core: base.cells.desk.goCore.get,
    window: base.cells.view.window.get,
    admissionClosed: () => done.desktopAdmission.closed(),
    configurationChanged: channels.configurationChanged,
  };
}

export async function startOwners(
  base: DesktopBase,
  done: DesktopSteps,
  admission: Admission,
  configuration: ProductConfigurationService,
  follow: (core: DesktopGoCore | null) => void,
  proceed: () => void,
) {
  const { cells, declarations } = base;
  const { buildIdentity, runtimeEnvironment, statePaths } = base.environment;
  const { url: chatGptUrl, e2eOrigin: e2eChatGptOrigin } = selectChatGptHome(
    process.env,
  );
  cells.chat.homeUrl.set(chatGptUrl);
  cells.chat.e2eOrigin.set(e2eChatGptOrigin);
  cells.chat.startupProfile.set(
    chatStartupProfile({
      environment: runtimeEnvironment,
      e2e: process.env.FAROL_E2E === "1",
      origin: cells.chat.e2eOrigin.get(),
      settings: () => readySettings(configuration),
      capture: captureChatStartupProfile,
    }),
  );
  await launchGoCore({
    compiled: declarations.compiledGoCore,
    configuration,
    start: async (currentSettings) => {
      const core = await runDesktopStartupBoundary("go-core", () =>
        startEngine(base, done, admission, currentSettings),
      );
      cells.desk.goCore.set(core);
      follow(core);
    },
    audit: () => noticeInterrupted(base, done),
    proceed,
    environment: runtimeEnvironment,
    buildId: buildIdentity.buildId,
    shellAvailable: () => cells.desk.goCore.get()!.shellAvailable,
    info: (line) => console.info(line),
    connectSettings: () =>
      runDesktopStartupBoundary("go-settings", () =>
        connectGoSettings(settingsPorts(base, done)),
      ),
    capture: () => configuration.captureLiveAttachment(),
  });
  proceed();
  cells.agent.store.set(
    new PrivateProductAgentStore({
      root: statePaths().productAgentInputs,
    }),
  );
  const homePath = await done.codexHostProcessHomePath();
  proceed();
  const connectorRuntime = new SecureMcpConnectorRuntime(
    {
      root: statePaths().secureMcpConnector,
      homePath,
      tempPath: app.getPath("temp"),
    },
    {
      core: cells.desk.goCore.get,
      onLifecycleObservation: done.reportOwnedBackendLifecycle,
    },
  );
  cells.connector.runtime.set(connectorRuntime);
  // Before any owner's command or recovery asks Go to admit something. A push
  // that is not answered leaves Go closed: it refuses, and the next one opens it.
  await done.openDesktopFacts(homePath);
  proceed();
  // Starts with the app, on the persisted port, and never autospawns a
  // host: see Decisions.md N04, item 1. The real chat-turn route (packet
  // N04c) is the already-running Route B provider: `routeBModelTurnHandler`
  // reads `routeBRuntime` at call time (it starts after this endpoint does,
  // via `contextHost.initializeRouteBRuntime()` below, and can also close before it), so
  // a request before start or after close still answers
  // FAROL_MODEL_ROUTE_UNAVAILABLE, never silently dropped or fabricated.
  // The one exception is this exact E2E seam: with FAROL_E2E=1 *and*
  // FAROL_MODEL_E2E_SYNTHETIC_REPLY set, requests get a synthetic
  // completed reply instead — proof that the "connected" indicator only
  // lights up once a request is actually served, with no real Codex or
  // ChatGPT account involved. It never activates outside that double gate.
  await openModelEndpoint({
    enabled: FAROL_MODEL_ENABLED,
    env: process.env,
    stateRoot: statePaths().modelEndpoint,
    model: ROUTE_B_MODEL,
    createLifecycle: (options) => new FarolModelLifecycle(options),
    publish: cells.desk.modelLifecycle.set,
    recordTurn: (handler) => recordedModelTurn(done.operationsStore(), handler),
    recordCompaction: (handler) =>
      recordedCompaction(done.operationsStore(), handler),
    syntheticTurn: done.modelHost.syntheticModelTurnHandler,
    routeBTurn: () =>
      routeBModelTurnHandler(
        () => done.contextHost.routeB.get()?.endpoint ?? null,
      ),
    routeBCompaction: () =>
      routeBModelCompactionHandler(
        () => done.contextHost.routeB.get()?.endpoint ?? null,
      ),
  });
}
