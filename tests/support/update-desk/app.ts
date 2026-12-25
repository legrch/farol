// Farol as one process of the update suite: the desktop's own startup, updater
// and Quit over the files of the slot it runs from, without windows. Its test
// is told what the window would show and sends what the window would send.
import os from "node:os";
import path from "node:path";
import { existsSync, readFileSync } from "node:fs";

import { composeAuthority } from "../../../apps/desktop/boot/authority";
import { createBase } from "../../../apps/desktop/boot/base";
import { composeConfiguration } from "../../../apps/desktop/boot/configuration";
import { composeServices } from "../../../apps/desktop/boot/services";
import { startDesktop } from "../../../apps/desktop/boot/startup";
import { desktopStatePaths } from "../../../apps/desktop/host/paths";
import { guardDiagnosticPipes } from "../../../apps/desktop/host/pipes";
import { app } from "./electron";
import { deskRoot } from "./root";
import { instrument } from "./steps";

const root = deskRoot(__dirname);
instrument();
const home = path.join(root, "home");
const slot = path.resolve(__dirname, "../../..");
const real = os.userInfo.bind(os);
os.userInfo = ((options?: never) => ({
  ...real(options),
  homedir: home,
})) as typeof os.userInfo;
Object.defineProperty(process, "execPath", {
  value: path.join(slot, "Contents/MacOS/Farol"),
});

const tell = (message: object) => void process.send?.(message);
const json = (name: string) =>
  JSON.parse(readFileSync(path.join(__dirname, name), "utf8"));

async function run() {
  guardDiagnosticPipes([process.stdout, process.stderr]);
  const build = json("build-identity.json");
  const declaration = json("core-artifact.json");
  const userData = app.getPath("userData");
  const statePaths = () =>
    desktopStatePaths({ userData, tmpdir: app.getPath("temp") });
  const none = () => undefined;
  const nothing = async () => undefined;
  const no = () => false;
  const inputs = {
    directory: __dirname,
    declarations: {
      compiledGoCore: declaration,
      compiledGoResources: null,
      compiledGoShell: null,
    },
    parts: {
      announceDrainedQuit: no,
      updateIdleCheckMs: 3_600_000,
      // The launcher that holds a helper beside a quitting app is macOS's.
      createDesktopHelperLifetime: () => ({
        available: () => true,
        retain: nothing,
      }),
    },
    environment: {
      buildIdentity: build,
      buildEnvironment: "preview",
      runtimeEnvironment: "preview",
      activeDesktopIdentity: {
        environment: "preview",
        chatGptPartition: "chatgpt",
        runtimePartition: "runtime",
      },
      displayProductName: "Farol",
      statePaths,
      windowMode: "hidden",
      demoMode: false,
      legacySetupTestMode: false,
      startupDelayMs: 0,
      isolatedE2EHome: undefined,
      expectedTasks: [],
    },
  } as never;
  // No embedded ChatGPT page: there is no window to hold one.
  const base = { ...createBase(inputs), embeddedBrowserEnabled: no };
  const operations = new Proxy(
    { begin: () => none, snapshot: async () => ({}) },
    { get: (own, name) => own[name as keyof typeof own] ?? none },
  );
  // What the pages, Codex and live tasks own does nothing here; a part of
  // the desktop this process does not have is said in its log.
  const absent = <T extends object>(name: string, parts: T): T =>
    new Proxy(parts, {
      get: (own, key) => {
        if (key in own || typeof key === "symbol") return Reflect.get(own, key);
        console.error(`absent ${name}.${key}`);
        return nothing;
      },
    });
  const stubs = {
    codexAgentOperationActive: no,
    operationsStore: () => operations,
    openedOperationsStore: none,
    liveTaskRoutes: new Map(),
    managedChatGptRoutes: new Set(),
    taskMutations: { inFlight: no, tryEnter: () => ({ release: none }) },
    taskOwner: { saved: async () => true },
    startupStage: (stage: string) => tell({ stage }),
    recentEnds: () => [],
    instance: () => ({ listenForSecondInstance: none }),
    showStartupSplash: none,
    reportOwnedBackendLifecycle: none,
    reportQualificationObservation: none,
    codexHostProcessHomePath: async () => home,
    contextHost: absent("contextHost", {
      recovery: { get: () => ({ status: "reconciled", unresolved: 0 }) },
      routeB: { get: () => null, set: none },
      initializeCodexContextController: nothing,
      reconcileContextAfterRestart: nothing,
      forgetController: none,
      replaceRouteTurns: none,
      initializeRouteBRuntime: nothing,
    }),
    modelHost: {},
    chatGptWindowPresentationOption: () => ({}),
    applyLayout: none,
    initializeLiveTaskState: nothing,
    recoverProductAgentExpiry: nothing,
    installIpc: none,
    installApplicationMenu: none,
    nativeMenuBarEnabled: no,
    startRuntime: nothing,
    ensureWindow: nothing,
    reconcileVisibleTestDisplay: none,
    reopenWindow: none,
    stopTaskAdmission: none,
    closeLiveTaskSaves: nothing,
    disposeChatGptRoutes: none,
    disposeTaskViews: none,
    stopRuntime: none,
    selectedVisibleTestPlacement: () => ({ bounds: {} }),
    // The ChatGPT page nothing is asked of here.
    createManagedChatGptRoute: () => {
      const idle = async () => ({
        ok: true,
        release: nothing,
        recheck: async () => ({ ok: true }),
      });
      return {
        preload: nothing,
        dispose: none,
        composerHoldsContent: async () => false,
        openTemporaryChat: nothing,
        captureConnectionCheckDocument: () => null,
        acquireUpdateIdle: idle,
        acquireUpdateClose: idle,
      };
    },
    readonlyAccountCommands: {},
    deepTestAcknowledgements: new Map(),
    deepTestRequests: new Map(),
  };
  const done = absent("done", stubs) as unknown as Parameters<
    typeof startDesktop
  >[1];
  Object.assign(
    done,
    composeAuthority(base, {
      desktopAdmission: () => done.desktopAdmission,
      codexAgentOperationActive: no,
      fenceRecovery: () => done.contextHost.recovery.get(),
      installedUpdates: () => done.installedUpdates,
      e2eTunnelClientExecutable: () => undefined,
    }),
  );
  Object.assign(
    done,
    composeServices(base, done, {
      applyLayout: none,
      stopsAnswered: () => done.connectorStops.answered(),
    }),
  );
  Object.assign(done, composeConfiguration(base, done));

  let shown = "";
  const show = () => {
    const view = done.installedUpdates.view;
    const next = JSON.stringify(view);
    if (next !== shown) tell({ view });
    shown = next;
  };
  setInterval(show, 10);
  process.on("message", (message: { command?: unknown; quit?: true }) => {
    if (message.quit) return app.quit();
    void done.installedUpdates.command(message.command).then(
      () => (show(), tell({ answered: true })),
      (error: unknown) => tell({ failed: String(error) }),
    );
  });
  await startDesktop(
    base,
    done,
    { ready: none, dispose: none } as never,
    () => true,
  );
  await done.installedUpdates.initialize();
  show();
  tell({ started: true, settings: existsSync(statePaths().state) });
}

run().catch((error: unknown) => {
  tell({ failed: String((error as Error).stack ?? error) });
  setTimeout(() => process.exit(70), 100);
});
