import { app } from "electron";
import { realpathSync } from "node:fs";
import { PrivateConnectorKeyStore } from "../../../src/apps/desktop/connector-key-store";
import { runDesktopStartupBoundary } from "../../../src/apps/desktop/desktop-startup-failure";
import { FarolModelLifecycle } from "../../../src/apps/desktop/farol-model-lifecycle";
import {
  routeBModelCompactionHandler,
  routeBModelTurnHandler,
} from "../../../src/apps/desktop/farol-model-endpoint";
import { FAROL_MODEL_ENABLED } from "../../../src/apps/desktop/foundation-feature-gates";
import { PrivateProductAgentStore } from "../../../src/apps/desktop/product-agent-store";
import type { ProductConfigurationService } from "../../../src/apps/desktop/product-configuration";
import { ROUTE_B_MODEL } from "../../../src/apps/desktop/route-b-runtime";
import { SecureMcpConnectorRuntime } from "../../../src/apps/desktop/secure-mcp-connector-runtime";
import { channels } from "../../../src/pkg/ipc/channels";
import { selectChatGptHome } from "../chat/home";
import { chatStartupProfile, readySettings } from "../chat/profile";
import { createCoreBrowser } from "../core/browser";
import { launchGoCore } from "../core/launch";
import { connectGoSettings } from "../core/settings";
import { startGoCore } from "../core/start";
import { GoChatBrowserDriver } from "../go-chat-browser";
import { createDesktopChatBrowser } from "../go-chat-host";
import { startDesktopGoCore } from "../go-core-host";
import { captureChatStartupProfile } from "../go-chat-startup-profile";
import { startProcessAudit } from "../operations/audit";
import {
  recordedCompaction,
  recordedModelTurn,
} from "../operations/model-turn";
import { openModelEndpoint } from "../runtime/endpoint";
import type { DesktopBase } from "./base";
import type { DesktopSteps } from "./steps";
import type { Admission } from "./steps";

// The owners startup builds over ready settings: the chat home and profile, the
// Go core, the connector's stores and the model endpoint.

export async function startOwners(
  base: DesktopBase,
  done: DesktopSteps,
  admission: Admission,
  configuration: ProductConfigurationService,
  proceed: () => void,
) {
  const { cells, directory, declarations } = base;
  const {
    buildIdentity,
    runtimeEnvironment,
    activeDesktopIdentity,
    displayProductName,
    statePaths,
  } = base.environment;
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
      cells.desk.goCore.set(
        await runDesktopStartupBoundary("go-core", () =>
          startGoCore({
            startDesktopGoCore,
            operationsStore: done.operationsStore,
            compiledArtifact: declarations.compiledGoCore,
            compiledResources: declarations.compiledGoResources,
            compiledShell: declarations.compiledGoShell,
            runtimeEnvironment,
            directory,
            executablePath: () => process.execPath,
            realpathSync,
            freshStartup: () => admission.freshStartup,
            previousHostAdmissionReady: admission.previousHostAdmissionReady,
            computerMcpLifecycle: done.connectorHost.computerMcpLifecycle,
            buildIdentity,
            installedUpdates: done.installedUpdates,
            stateRoot: admission.stateRoot,
            home: () => app.getPath("home"),
            settings: currentSettings,
            reportOwnedBackendLifecycle: done.reportOwnedBackendLifecycle,
            reportQualificationObservation: done.reportQualificationObservation,
            browser: createCoreBrowser({
              createBrowser: createDesktopChatBrowser,
              createDriver: (dependencies) =>
                new GoChatBrowserDriver(dependencies),
              partition: activeDesktopIdentity.chatGptPartition,
              operationsStore: done.operationsStore,
              startupProfile: cells.chat.startupProfile.get,
              homeUrl: cells.chat.homeUrl.get,
              e2eOrigin: cells.chat.e2eOrigin.get,
              createRoute: done.createManagedChatGptRoute,
              displayProductName,
            }),
          }),
        ),
      );
    },
    audit: () =>
      startProcessAudit({
        core: cells.desk.goCore.get,
        operationsStore: done.operationsStore,
        archivedShell: () =>
          done.connectorHost.computerMcpLifecycle().hasInterruptedShellHistory,
        warn: (message) => console.warn(message),
        proceed,
        setCollector: cells.desk.processAuditCollector.set,
        setObserver: cells.desk.processAuditObserver.set,
      }),
    proceed,
    environment: runtimeEnvironment,
    buildId: buildIdentity.buildId,
    shellAvailable: () => cells.desk.goCore.get()!.shellAvailable,
    info: (line) => console.info(line),
    connectSettings: () =>
      runDesktopStartupBoundary("go-settings", () =>
        connectGoSettings({
          configuration: cells.desk.configuration.get,
          core: cells.desk.goCore.get,
          window: cells.view.window.get,
          admissionClosed: () => done.desktopAdmission.closed(),
          ownerId: "owner-desktop",
          configurationChanged: channels.configurationChanged,
        }),
      ),
  });
  proceed();
  cells.agent.store.set(
    new PrivateProductAgentStore({
      root: statePaths().productAgentInputs,
    }),
  );
  const credentialStore = new PrivateConnectorKeyStore({
    root: statePaths().secureMcpCredential,
  });
  cells.connector.credentialStore.set(credentialStore);
  const homePath = await done.codexHostProcessHomePath();
  proceed();
  const connectorRuntime = new SecureMcpConnectorRuntime(
    {
      root: statePaths().secureMcpConnector,
      homePath,
      tempPath: app.getPath("temp"),
      electronPath: done.installedUpdates.resources().executable,
      recheckExecution: done.installedUpdates.resources().recheck,
    },
    { onLifecycleObservation: done.reportOwnedBackendLifecycle },
  );
  cells.connector.runtime.set(connectorRuntime);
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
  return credentialStore;
}
