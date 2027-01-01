import { app } from "electron";
import { realpathSync } from "node:fs";
import { runDesktopStartupBoundary } from "../host/reason";
import type { ProductConfigurationService } from "../settings/product";
import { SecureMcpConnectorRuntime } from "../computer/connector/remote";
import { channels } from "../ipc/channels";
import { selectChatGptHome } from "../chat/startup/home";
import { chatStartupProfile, savedSettings } from "../chat/startup/profile";
import { createCoreBrowser } from "../engine/browser";
import { launchGoCore, launchOwner, type CoreSettings } from "../engine/launch";
import { connectGoSettings, type GoSettingsPorts } from "../engine/settings";
import { startGoCore, type GoCoreStartPorts } from "../engine/start";
import { GoChatBrowserDriver } from "../chatgpt/driver/chat";
import { createDesktopChatBrowser } from "../chat/host";
import { startDesktopGoCore, type DesktopGoCore } from "../engine/host";
import { captureChatStartupProfile } from "../chat/startup/startup";
import { noticeInterruptedCommand } from "../operations/interrupted";
import type { DesktopBase } from "./base";
import type { DesktopSteps } from "./steps";
import type { Admission } from "./steps";

// The owners startup builds over the settings: the chat home and profile, the
// Go core and the connector's stores.

/**
 * Starts the engine over the profile and the state of this launch, the first
 * time and, with `watch`, in place of a lost one. Null where Quit gave it up.
 */
export function startEngine(
  base: DesktopBase,
  done: DesktopSteps,
  admission: Admission,
  settings: CoreSettings,
  watch?: GoCoreStartPorts["watch"],
): Promise<DesktopGoCore | null> {
  const { cells, directory, declarations } = base;
  const {
    buildIdentity,
    runtimeEnvironment,
    buildEnvironment,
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
    buildEnvironment,
    directory,
    executablePath: () => process.execPath,
    realpathSync,
    freshStartup: () => freshStartup,
    previousHostAdmissionReady,
    buildIdentity,

    stateRoot,
    home: () => app.getPath("home"),
    trustedTemp: () => realpathSync(app.getPath("temp")),
    reading: done.startupReading,

    ...settings,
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
  await launchGoCore({
    compiled: declarations.compiledGoCore,
    configuration,
    start: (currentSettings) =>
      runDesktopStartupBoundary("go-core", () =>
        launchOwner(
          configuration,
          () => startEngine(base, done, admission, currentSettings),
          (core) => {
            cells.desk.goCore.set(core);
            follow(core);
          },
        ),
      ),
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
    capture: () => {
      cells.chat.startupProfile.set(
        chatStartupProfile({
          environment: runtimeEnvironment,
          e2e: process.env.FAROL_E2E === "1",
          origin: cells.chat.e2eOrigin.get(),
          settings: () => savedSettings(cells.desk.goCore.get(), configuration),
          capture: captureChatStartupProfile,
        }),
      );
    },
  });
  proceed();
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
}
