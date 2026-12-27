import { app, BrowserWindow, dialog, powerMonitor } from "electron";
import os from "node:os";
import { promises as rawFs } from "original-fs";
import { createInstalledUpdateRuntime } from "../update/runtime";
import { ChatGptSignInBlockLedger } from "../../../src/apps/desktop/chatgpt/route";
import { channels } from "../../../src/pkg/ipc/channels";
import { engineDown } from "../../../src/pkg/ipc/runtime";
import { createOperationLedger } from "../chat/ledger";
import { createPreparedTasks } from "../chat/prepared";
import { createRetainedConversation } from "../chat/retained";
import { assembleConnector } from "../connector/assembly";
import { DesktopAdmission } from "../host/admission";
import { desktopCodexConfigPath } from "../host/settings";
import { retainedRoutes } from "../host/stop";
import { createUpdateDockAttention } from "../update/attention";
import { createInstalledUpdateHost } from "../update/host";
import { configurationNotice } from "../window/notify";
import type { AuthorityStep } from "./authority";
import type { DesktopBase } from "./base";
import type { ShellStep } from "./shell";
import type { TaskStep } from "./tasks";

// Admission, the connector and the installed update host. Nothing here starts;
// each reads later owners when it runs.

export type ServiceStepPorts = Readonly<{
  applyLayout: () => void;
  /** No Stop of the owner is without a done answer. */
  stopsAnswered: () => boolean;
}>;

export function composeServices(
  base: DesktopBase,
  done: AuthorityStep & TaskStep & ShellStep,
  later: ServiceStepPorts,
) {
  const { cells, parts } = base;
  const {
    buildIdentity,
    buildEnvironment,
    activeDesktopIdentity,
    runtimeEnvironment,
    isolatedE2EHome,
    statePaths,
    windowMode,
    allowPrimaryDisplay,
    sidecarDisplayOnly,
  } = base.environment;
  // Go's ledger of ChatGPT operations, over whichever core is there.
  const operationLedger = createOperationLedger(
    () => cells.desk.goCore.get()?.operations ?? null,
  );
  // Go's prepared ChatGPT task; its removal of old copies is what Quit waits for.
  const preparedTasks = createPreparedTasks(
    () => cells.desk.goCore.get()?.preparedTasks ?? null,
    cells.chatTask.stagingCleanups,
    () => cells.chatTask.readonlyTask.get()?.operationId,
  );
  // Go's saved conversation, as it last answered it.
  const retainedConversation = createRetainedConversation(
    () => cells.desk.goCore.get()?.retainedConversation ?? null,
    () => base.pageNotice.conversationSetAside(),
    () => base.pageNotice.conversationUnread(),
  );
  // Pending owners are read lazily; construction does not observe later state.
  const desktopAdmission = new DesktopAdmission(
    {
      chatGptReadonlyTask: () => cells.chatTask.readonlyTask.get() !== null,
      directChatStart: () => cells.chat.directStart.get() !== null,
      workspaceEdit: () => cells.work.edit.get() !== null,
      codexAgent: () => done.codexAgentOperationActive(),
      connectorStart: () => cells.connector.startInFlight.get() !== null,
      engineRestart: () => cells.run.engine.get() === "restarting",
      engineDown: () => engineDown(cells.run.engine.get()),
    },
    done.desktopFacts,
    () => cells.desk.goCore.get()?.hurry() ?? (() => undefined),
  );
  // The connector host; see apps/desktop/connector/assembly. Supervision is
  // built here, where its status tracker always was, and reads each owner below
  // when a predicate runs.
  const connectorHost = assembleConnector({
    state: cells.connector,
    configuration: cells.desk.configuration.get,
    desktopGoCore: cells.desk.goCore.get,
    window: cells.view.window.get,
    selectedTaskId: cells.surface.selectedTaskId.get,
    chatGptRoute: cells.chat.route.get,
    liveTaskRoutes: () => done.liveTaskRoutes,
    powerMonitor: () => powerMonitor,
    desktopAdmission,
    buildIdentity,
    runtimeEnvironment,
    isolatedE2EHome,
    operationsStore: done.operationsStore,
    configurationFailure: base.configurationFailure,
    embeddedBrowserEnabled: base.embeddedBrowserEnabled,
    chatGptTaskAdmissionReady: base.chatGptTaskAdmissionReady,
    showMessageBox: (owner, options) => dialog.showMessageBox(owner, options),
  });

  const installedUpdates = createInstalledUpdateHost({
    buildEnvironment,
    sidecarOnly:
      windowMode === "secondary-visible" &&
      sidecarDisplayOnly &&
      !allowPrimaryDisplay,
    directory: base.directory,
    build: buildIdentity,
    goCoreArtifact: base.declarations.compiledGoCore,
    desktopGoCore: cells.desk.goCore.get,
    physicalFiles: rawFs,
    createRuntime: createInstalledUpdateRuntime,
    idleCheckMs: parts.updateIdleCheckMs,
    helperLifetime: () => parts.desktopLifetimePipes() !== undefined,
    operations: done.operationsStore,
    userData: () => app.getPath("userData"),
    codexConfig: () =>
      desktopCodexConfigPath(
        buildEnvironment,
        activeDesktopIdentity,
        os.homedir(),
      ),
    quit: () => app.quit(),
    publish: (view) => {
      cells.view.window
        .get()
        ?.webContents.send(channels.installedUpdateState, view);
    },
    attention: createUpdateDockAttention({
      // Ordinary owner launch on macOS only; never hidden, secondary or E2E runs.
      enabled:
        process.platform === "darwin" &&
        windowMode === "default" &&
        process.env.FAROL_E2E !== "1",
      focused: () => BrowserWindow.getFocusedWindow() !== null,
      bounce: () => {
        app.dock?.bounce("informational");
      },
    }),
    configurationChanged: configurationNotice(cells.view.window.get),
    admission: desktopAdmission,
    configuration: cells.desk.configuration.get,
    authority: done.desktopAuthority,
    taskMutations: () => done.taskMutations,
    connection: () => cells.desk.goCore.get()?.connection ?? null,
    stopsAnswered: () => later.stopsAnswered(),
    routes: () => [
      ...done.managedChatGptRoutes,
      ...retainedRoutes(cells.chat.route.get()),
    ],
    saved: async () =>
      (await done.taskOwner.saved()) &&
      (await retainedConversation.saved()) &&
      (await operationLedger.saved()),
    launchRoot: () => statePaths().secureMcpLaunch,
    drained: (work) => connectorHost.lifetime.drained(work),
    stage: done.startupStage,
    applyLayout: later.applyLayout,
  });

  // The most recent content-free block the sign-in surface reported (host,
  // permission name, or load-failure code only — see
  // `ChatGptSignInBlockedDiagnostic`). The ledger starts every sign-in attempt
  // clean, so a stale block from a previous attempt is never shown as current
  // (UX34-07); the rule itself is unit-tested with the ledger.
  const chatGptSignInBlocked = new ChatGptSignInBlockLedger();
  return {
    desktopAdmission,
    connectorHost,
    installedUpdates,
    chatGptSignInBlocked,
    operationLedger,
    preparedTasks,
    retainedConversation,
  };
}

export type ServiceStep = ReturnType<typeof composeServices>;
