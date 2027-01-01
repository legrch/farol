import { EventEmitter } from "node:events";
import { readFileSync } from "node:fs";
import { mkdtemp, readFile, rm, stat } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { performance } from "node:perf_hooks";
import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  onTestFinished,
  vi,
} from "vitest";
import { startDesktop } from "../../apps/desktop/boot/startup";
import { runPrimaryStartup } from "../../apps/desktop/host/startup/primary";
import { hostCells } from "../../apps/desktop/host/state";
import { runMarkerPath } from "../../apps/desktop/host/recovery/marker";
import { leaveRunMarker } from "../support/marker";
import {
  createOperationLedger,
  type LedgerBridge,
} from "../../apps/desktop/chat/preview/ledger";
import {
  createRetainedConversation,
  type RetainedBridge,
} from "../../apps/desktop/chat/history/retained";
import { ledgerBridge } from "../support/ledger";
import { done as answered, preparedBridge } from "../support/prepared";
import { createPreparedTasks } from "../../apps/desktop/chat/preview/prepared";
import { createInstance } from "../../apps/desktop/host/instance/instance";
import { terminateNow } from "../../apps/desktop/host/quit/quit";
import { createGracefulQuitSignals } from "../../apps/desktop/host/quit/signal";
import { createShellRequests } from "../../apps/desktop/shell/request";
import { createTaskSurface } from "../../apps/desktop/chat/tabs/surface";
import { mainWindow } from "../../apps/desktop/window/main";
import { WindowOpenCoordinator } from "../../apps/desktop/window/policy";
import { scriptedConnection } from "../support/connection";
import { openAdmission, openFacts } from "../support/desktop-admission";
import { createLostChat } from "../../apps/desktop/chat/preview/lost";
import { createConnectorStops } from "../../apps/desktop/computer/connector/stops";
import { engineDown } from "../../apps/desktop/ipc/shell/runtime";

// The real startup steps with the real Quit assembly, over a private state
// root: a Quit arrives from the menu or the menu bar while one step is in
// flight. Electron, the owners and the window are fakes; no window is shown and
// nothing is killed. `native-exit` is a Quit nothing held: Electron would end
// the process there, with no drain and no receipt. A core that is lost once the
// start is over is replaced through the same owners and the same Quit; the order
// of that is core/replace.ts, and here is what main makes of its steps.

const host = vi.hoisted(() => {
  type QuitEvent = { preventDefault(): void };
  const state = {
    listeners: [] as ((event: QuitEvent) => void)[],
    log: [] as string[],
    userData: "",
    core: null as null | Promise<unknown>,
    menuQuit: null as null | (() => void),
    abandon: null as null | AbortSignal,
    cleanup: Promise.resolve() as Promise<void>,
    configuring: Promise.resolve() as Promise<void>,
    /** The open changes of the owner that the last start was told of. */
    unanswered: undefined as readonly object[] | undefined,
    /** The Computer each start named. */
    computers: [] as (string | undefined)[],
    readying: Promise.resolve() as Promise<void>,
    admitting: Promise.resolve() as Promise<void>,
    /** The release of the startup lease, after the run marker was published. */
    releasing: Promise.resolve() as Promise<void>,
    activates: [] as (() => void)[],
    splashes: 0,
    /** Native windows that exist, and who listens for the last one closing. */
    windows: new Set<object>(),
    allClosed: [] as (() => void)[],
    moved: [] as (() => void)[],
  };
  // Electron quits with the last window until someone listens.
  const closed = (window: object) => {
    if (!state.windows.delete(window) || state.windows.size > 0) return;
    if (state.allClosed.length === 0) app.quit();
    for (const listener of state.allClosed) listener();
  };
  const app = {
    on: (event: string, listener: (value: QuitEvent) => void) => {
      if (event === "before-quit") state.listeners.push(listener);
      if (event === "activate")
        state.activates.push(listener as unknown as () => void);
      if (event === "window-all-closed")
        state.allClosed.push(listener as unknown as () => void);
    },
    removeListener: (event: string, listener: () => void) => {
      if (event === "activate")
        state.activates = state.activates.filter((one) => one !== listener);
    },
    prependListener: (event: string, listener: (v: QuitEvent) => void) => {
      if (event === "before-quit") state.listeners.unshift(listener);
    },
    once: () => {},
    quit: () => {
      let prevented = false;
      for (const listener of state.listeners)
        listener({ preventDefault: () => void (prevented = true) });
      if (!prevented) state.log.push("native-exit");
    },
    exit: (code: number) => void state.log.push(`exit:${code}`),
    whenReady: () => state.readying,
    isReady: () => false,
    hasSingleInstanceLock: () => true,
    getPath: () => state.userData,
    dock: undefined,
  };
  return { state, app, closed };
});

vi.mock("electron", () => {
  const store = { flushStorageData: () => {}, cookies: { flushStore() {} } };
  return {
    app: host.app,
    screen: {
      on: (event: string, listener: () => void) => {
        host.state.log.push(event);
        host.state.moved.push(listener);
      },
    },
    session: { defaultSession: store, fromPartition: () => store },
    BrowserWindow: class {},
    dialog: {},
  };
});
vi.mock("original-fs", async () => ({
  promises: (await import("node:fs")).promises,
}));
vi.mock("../../apps/desktop/host/startup/promotion", () => ({
  withStartupPromotionLease: (
    ...args: [
      unknown,
      unknown,
      (verify: () => Promise<boolean>, lease: object) => unknown,
    ]
  ) => {
    host.state.log.push("admission");
    return host.state.admitting.then(async () => {
      const clean = await args[2](async () => true, {});
      host.state.log.push("marked");
      await host.state.releasing;
      return clean;
    });
  },
}));
vi.mock("../../apps/desktop/settings/service", () => ({
  createConfigurationService: async () => {
    host.state.log.push("configuration");
    await host.state.configuring;
    return {
      snapshot: () => ({
        status: "ready",
        settings: {
          setup: {
            journey: { dismissed: true, currentStep: "chatgpt" },
            computer: { verified: null },
          },
          general: { openAtLaunch: "home", sidebarDefault: "full" },
          connectors: { secureMcp: { credential: "absent" } },
          nativeHosts: { taskRoute: null },
          computer: { computerId: "shown", pendingEdit: null },
        },
      }),
      captureLiveAttachment: async () => ({ ok: true }),
      attachDocuments: () => {},
      replaceDocuments: async () => void host.state.log.push("settings-again"),
      // Go settles the connector key at launch; there is none.
      custody: async () => ({ answer: { status: "done", stored: false } }),
    };
  },
}));
vi.mock("../../apps/desktop/engine/host", async (original) => ({
  ...(await original<object>()),
  checkSavedSettings: async () => {},
}));
vi.mock("../../apps/desktop/host/recovery/admission", async (original) => ({
  ...(await original<object>()),
  preserveFreshStartHistory: async () => {},
}));
vi.mock("../../apps/desktop/engine/start", () => ({
  coreArtifactRoot: () => "/fixture",
  startGoCore: (ports: {
    watch?: { spawning(): void; unanswered(): readonly object[] };
    freshStartup(): boolean;
    computerId(): string | undefined;
    abandon: AbortSignal;
  }) => {
    host.state.abandon = ports.abandon;
    host.state.computers.push(ports.computerId());
    host.state.log.push(
      ports.watch ? `core-again:${ports.freshStartup()}` : "core-starting",
    );
    ports.watch?.spawning();
    host.state.unanswered = ports.watch?.unanswered();
    return host.state.core;
  },
}));
// The lease is a lock of macOS; nobody holds one here.
vi.mock("../../apps/desktop/host/startup/lease", async (original) => ({
  ...(await original<object>()),
  isPromotionLeaseHeldSync: () => false,
}));
vi.mock("../../apps/desktop/computer/connector/remote", () => ({
  SecureMcpConnectorRuntime: class {
    constructor() {
      host.state.log.push("connector-runtime");
    }
    isRunning() {
      return false;
    }
    reset() {
      host.state.log.push("connector-reset");
    }
  },
}));
vi.mock("../../apps/desktop/shell/tray", () => ({
  menuBarIconState: () => "idle",
  createMenuBar: (actions: { quit: () => void }) => {
    host.state.menuQuit = actions.quit;
    return () => void host.state.log.push("dispose-menu-bar");
  },
}));

function deferred<T = void>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}

let root = "";

beforeEach(async () => {
  root = await mkdtemp(path.join(os.tmpdir(), "farol-startup-quit-"));
  host.state.listeners = [];
  host.state.log = [];
  host.state.computers = [];
  host.state.userData = root;
  host.state.menuQuit = null;
  host.state.cleanup = Promise.resolve();
  host.state.configuring = Promise.resolve();
  host.state.readying = Promise.resolve();
  host.state.activates = [];
  host.state.splashes = 0;
  host.state.admitting = Promise.resolve();
  host.state.releasing = Promise.resolve();
  host.state.windows = new Set();
  host.state.allClosed = [];
  host.state.moved = [];
  vi.useFakeTimers({
    toFake: [
      "setTimeout",
      "clearTimeout",
      "setInterval",
      "clearInterval",
      "Date",
    ],
  });
});

afterEach(async () => {
  vi.useRealTimers();
  for (const cells of fixtures.splice(0))
    await cells.quit.trace.get()?.flushed();
  await rm(root, { recursive: true, force: true });
});

// Lets real filesystem work finish without moving the fake clock.
async function until(done: () => boolean) {
  const limit = performance.now() + 4_000;
  while (!done()) {
    if (performance.now() > limit)
      throw new Error(`stuck after: ${host.state.log.join(", ")}`);
    await new Promise((resolve) => setImmediate(resolve));
  }
}
const logged = (entry: string) => () => host.state.log.includes(entry);
const exited = () => host.state.log.some((entry) => entry.startsWith("exit:"));
const idle = async () => {
  for (let turn = 0; turn < 20; turn += 1)
    await new Promise((resolve) => setImmediate(resolve));
};

// The main window, its admission, the selected task's surface and the readiness
// predicate are the real ones; only the native window and the ChatGPT route are
// controlled. The splash is a native window too.
function realWindow(
  parts: Readonly<{
    cells: ReturnType<typeof hostCells>;
    desktopAdmission: ReturnType<typeof openAdmission>;
    done: Record<string, unknown>;
    root: string;
  }>,
  page: () => Promise<Readonly<{ status: "opened" | "unreachable" }>>,
  shell: Promise<void> = Promise.resolve(),
  displays?: { id: number }[],
) {
  const { cells, desktopAdmission } = parts;
  const { log, windows } = host.state;
  const shown: FakeWindow[] = [];
  const placed: number[] = [];
  class FakeWindow {
    private destroyed = false;
    private listeners = new Map<string, (() => void)[]>();
    webContents = {
      setWindowOpenHandler: () => {},
      on: () => {},
      send: () => {},
      focus: () => {},
      isDestroyed: () => this.destroyed,
    };
    constructor() {
      windows.add(this);
    }
    on(name: string, listener: () => void) {
      this.listeners.set(name, [...(this.listeners.get(name) ?? []), listener]);
    }
    loadFile() {
      log.push("shell-load");
      return shell;
    }
    isDestroyed = () => this.destroyed;
    isFocused = () => false;
    isFullScreen = () => false;
    isMinimized = () => false;
    getWindowButtonPosition = () => ({ x: 0, y: 0 });
    show() {
      shown.push(this);
      log.push("show");
    }
    showInactive() {
      this.show();
    }
    hide() {}
    setBounds(bounds: { x: number }) {
      placed.push(bounds.x);
    }
    close() {
      for (const listener of this.listeners.get("close") ?? []) listener();
      this.destroyed = true;
      for (const listener of this.listeners.get("closed") ?? []) listener();
      host.closed(this);
    }
  }

  cells.surface.selectedTaskId.set("task-1");
  const task = (taskId: string) => ({
    taskId,
    sessionId: `session-${taskId}`,
    turnId: `turn-${taskId}`,
  });
  const observe = vi.fn(async () => ({ status: "done" }));
  const surface = createTaskSurface({
    currentWindow: cells.view.window.get,
    demoMode: false,
    channels: { tasksState: "tasks" },
    desktopAdmission,
    owner: {
      state: { revision: 1, tasks: [task("task-1"), task("task-2")] },
      ref: task,
      observe,
    } as never,
    liveTaskRoutes: new Map([["task-1", { open: page as never }]]),
    taskSurfaceFailures: cells.views.taskSurfaceFailures,
    parseResult: (value) => value,
    publishTaskSurfaceStatus: (status) => void log.push(`page:${status.state}`),
    applyLayout: () => {},
    focusForLayoutAfterRendererCommit: () => {},
  });
  const other = {
    open: async () => {
      log.push("background-open");
      return { status: "opened" };
    },
  };
  const main = mainWindow({
    state: {
      get window() {
        return cells.view.window.get();
      },
      set window(value) {
        cells.view.window.set(value);
      },
      get quitInProgress() {
        return desktopAdmission.quitInProgress;
      },
      get windowPresentationReady() {
        return cells.view.presentationReady.get();
      },
      set windowPresentationReady(value) {
        cells.view.presentationReady.set(value);
      },
      runtimeState: "ready",
      get selectedTaskId() {
        return cells.surface.selectedTaskId.get();
      },
    },
    BrowserWindow: FakeWindow as never,
    surfaces: {
      attachTaskViews: () => {},
      createTaskViews: async () => {},
      disposeTaskViews: () => {},
      detachTaskViews: () => {},
    } as never,
    taskSurfaceFailures: cells.views.taskSurfaceFailures,
    coordinator: new WindowOpenCoordinator(),
    nativeViewVisibility: { detachHost: () => {} },
    buildEnvironment: "preview",
    buildIdentity: { buildId: "build" },
    displayWindowTitle: "Farol",
    initialWindowSize: { width: 800, height: 600 },
    // With displays given, the Dev window keeps to the one beside the primary.
    ...(displays
      ? {
          windowMode: "secondary-visible",
          devSecondaryDisplay: true,
          screen: {
            getAllDisplays: () => displays,
            getPrimaryDisplay: () => displays[0],
          },
          aboutPanel: () => null,
        }
      : { windowMode: "default" }),
    managedChatGptRoutes: new Set(),
    liveTaskRoutes: new Map([
      ["task-1", { open: page }],
      ["task-2", other],
    ]),
    demoMode: false,
    platform: "darwin",
    writeLog: () => {},
    directory: parts.root,
    observeRendererLifecycle: () => {},
    handleShortcut: () => false,
    applyLayout: () => {},
    focusForLayoutAfterRendererCommit: () => {},
    openLiveTaskSurface: surface.openLiveTaskSurface,
    closeStartupSplash: () => closeSplash(),
    reportWindowFailure: () => void log.push("window-failed"),
  } as never);
  const instance = createInstance({
    app: host.app,
    desktopAdmission,
    runtimeStopping: () => false,
    runtimeState: cells.run.state.get,
    window: cells.view.window.get,
    openedAtStartup: cells.view.openedAtStartup.get,
    taskViewKinds: cells.views.taskViewKinds,
    expectedTasks: [],
  } as never);
  let splash: object | null = null;
  function closeSplash() {
    const current = splash;
    splash = null;
    if (!current) return;
    log.push("splash-closed");
    host.closed(current);
  }
  // Settings as the application menu asks for it.
  const actions: string[] = [];
  const requests = createShellRequests({
    closed: () => desktopAdmission.closed(),
    contain: (work) => work(),
    ensureWindow: main.ensureWindow,
    window: cells.view.window.get,
    publishShellAction: (action) => void actions.push(action),
  });
  return {
    observe,
    placed,
    shown,
    actions,
    requestSettings: requests.requestSettings,
    steps: {
      instance: () => instance,
      ensureWindow: main.ensureWindow,
      reopenWindow: main.reopenWindow,
      reconcileVisibleTestDisplay: main.reconcileVisibleTestDisplay,
      startRuntime: async () => {
        log.push("runtime");
        cells.run.state.set("ready");
      },
      showStartupSplash: () => {
        if (splash) return;
        splash = {};
        windows.add(splash);
        log.push("splash");
      },
      closeStartupSplash: closeSplash,
    },
  };
}

const fixtures: ReturnType<typeof hostCells>[] = [];

function fixture(
  options: Readonly<{
    launcherWatched?: boolean;
    core?: Promise<unknown>;
    window?: Promise<void>;
    /** The last thing startup waits for: that Go holds the desktop's facts. */
    told?: Promise<void>;
    /** The local runtime start, which rejects when its recheck is refused. */
    runtime?: Promise<"ready">;
    /** The splash is the only window, so closing it quits the app. */
    splashQuits?: boolean;
    /** The Go ledger of one-shot ChatGPT operations. */
    ledger?: LedgerBridge;
    /** Go's saved ChatGPT conversation. */
    record?: RetainedBridge;
    disposeRoutes?: () => void;
    /**
     * The real main window, task surface and readiness over fake native
     * windows; this is how the selected task's ChatGPT page loads.
     */
    page?: () => Promise<Readonly<{ status: "opened" | "unreachable" }>>;
    /** The load of the shell document in that window. */
    shell?: Promise<void>;
    /** The displays of a Dev window; without them it is an ordinary window. */
    displays?: { id: number }[];
    /** Reads the icon of the application. */
    icon?: () => unknown;
    /** What Go answers to a Stop of the connector. */
    stops?: "unknown";
    /** The owner's changes that may not be saved. */
    unanswered?: readonly object[];
  }> = {},
) {
  const { log } = host.state;
  const coreClose = vi.fn(async () => void log.push("core-close"));
  const lost: (() => void)[] = [];
  const ended: ((end: { terminal: object }) => void)[] = [];
  const resumes: unknown[] = [];
  const scripted = scriptedConnection({
    stops: options.stops ?? "done",
    stopped: (kind) => log.push(`connector-stop:${kind}`),
    resumed: (signal) => resumes.push(signal),
  });
  const core = {
    close: coreClose,
    onLost: (listener: () => void) => lost.push(listener),
    onEnded: (listener: (end: { terminal: object }) => void) =>
      ended.push(listener),
    withdrawBrowser: () => void log.push("browser-withdrawn"),
    discard: async () => void log.push("core-discard"),
    abortStartup: async () => void log.push("core-abort"),
    interruptedCommand: async () => false,
    historyContext: null,
    shellAvailable: false,
    connection: scripted.link,
  };
  host.state.core = options.core ?? Promise.resolve(core);
  const cells = hostCells("");
  fixtures.push(cells);
  const statePaths = () =>
    new Proxy({} as Record<string, string>, {
      get: (_, key) => (key === "state" ? root : path.join(root, String(key))),
    });
  const base = {
    cells,
    directory: root,
    declarations: {
      compiledGoCore: {},
      compiledGoResources: null,
      compiledGoShell: null,
    },
    parts: { announceQuit: () => false },
    embeddedBrowserEnabled: () => false,
    environment: {
      buildIdentity: { buildId: "build", product: "Farol" },
      buildEnvironment: "preview",
      runtimeEnvironment: "preview",
      runtimeState: {},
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
    },
  };
  const desktopAdmission = openAdmission({
    engineDown: () => engineDown(cells.run.engine.get()),
  });
  const opened =
    (name: string, work: Promise<unknown> = Promise.resolve()) =>
    async () => {
      log.push(name);
      await work;
    };
  const connector = {
    lifetime: {
      hasInterruptedShellHistory: async () => false,
      engineReplaced: () => void log.push("fence-forgotten"),
    },
    connectorTransportWatch: { current: null },
    connectorTransportTimer: { current: null },
    connectorConnection: { close: () => {} },
    connectorStatusTimer: { current: null },
    currentConnectionStatus: () => ({ state: "off", label: "Off" }),
    startConnectorTransportWatch: () => void log.push("transport-watch"),
    followConnection: () => {},
    commands: () => ({}),
  };
  const connectorStops = createConnectorStops(
    (kind) => kind.startsWith("computer."),
    cells.desk.goCore.get,
  );
  const operationLedger = createOperationLedger(() => options.ledger ?? null);
  // Go's clean-up of the attachment copies an earlier run left.
  const prepared = preparedBridge({
    recover: async () => {
      log.push("staging-cleanup");
      return host.state.cleanup.then(
        () => answered({}),
        () => ({ status: "refused" as const, code: "X" }),
      );
    },
  });
  const done = {
    desktopAdmission,
    desktopFacts: {
      ...openFacts(),
      changed: async () => {
        log.push("told");
        await options.told;
        return true;
      },
    },
    openDesktopFacts: async () => {
      log.push("facts");
      return true;
    },
    instance: () => ({
      listenForSecondInstance: () => {},
      isPrimaryReady: () =>
        !desktopAdmission.quitInProgress && cells.view.window.get() === null,
    }),
    startupStage: (stage: string) => void log.push(`stage:${stage}`),
    showStartupSplash: () => {
      host.state.splashes += 1;
      log.push("splash");
    },
    closeStartupSplash: () => void log.push("splash-closed"),
    brandImage: options.icon ?? (() => ({})),
    operationsStore: () => ({ record: () => {}, snapshot: async () => ({}) }),
    openedOperationsStore: () => undefined,
    connectorHost: connector,
    reportOwnedBackendLifecycle: () => {},
    reportQualificationObservation: () => {},
    createManagedChatGptRoute: () => ({ dispose: () => {} }),
    codexHostProcessHomePath: async () => root,
    recoverTaskContexts: opened("context"),
    chatGptWindowPresentationOption: () => ({}),
    signInChatGptSurfaceFactory: () => ({}),
    recordChatGptSignInOutcome: () => {},
    chatGptSignInBlocked: { current: () => null },
    applyLayout: () => {},
    liveTaskRegistry: {},
    initializeLiveTaskState: opened("task-state"),
    installIpc: () => void log.push("ipc"),
    installApplicationMenu: () => void log.push("menu"),
    nativeMenuBarEnabled: () => true,
    productTasksState: () => ({ tasks: [] }),
    startRuntime: async () => {
      log.push("runtime");
      if (options.runtime) cells.run.state.set(await options.runtime);
    },
    ensureWindow: opened("window", options.window),
    reopenWindow: () => {},
    reconcileVisibleTestDisplay: () => {},
    closeLiveTaskSaves: async () => {},
    operationLedger,
    preparedTasks: createPreparedTasks(
      () => prepared,
      cells.chatTask.stagingCleanups,
    ),
    retainedConversation: createRetainedConversation(
      () => options.record ?? null,
    ),
    disposeChatGptRoutes: options.disposeRoutes ?? (() => {}),
    disposeTaskViews: () => {},
    stopRuntime: () => {},
    selectedVisibleTestPlacement: () => ({ bounds: {} }),
    configureProduct: async () => ({ ok: true }),
    taskMutations: { inFlight: () => false },
    connectorStops,
    desktopAuthority: { unanswered: () => options.unanswered ?? [] },
    lostChat: createLostChat({
      conversation: cells.chat.readonlyConversation,
      directStart: cells.chat.directStart,
      readonlyTask: cells.chatTask.readonlyTask,
      configurationFailure: () => ({}) as never,
      snapshot: () => ({}) as never,
    }),
  };
  const real = options.page
    ? realWindow(
        { cells, desktopAdmission, done, root },
        options.page,
        options.shell,
        options.displays,
      )
    : null;
  if (real) Object.assign(done, real.steps);
  // The real bridge over signals that only the test sends.
  const sent = new EventEmitter();
  const bridge = createGracefulQuitSignals({
    signals: sent,
    launcherGone: cells.quit.launcherGone,
    launcherWatched: cells.quit.launcherWatched,
    launcherTimeout: () =>
      cells.quit.launcherTimeout(() => terminateNow(process, host.app)),
    watchLauncher: (gone) => {
      if (!options.launcherWatched) return null;
      sent.on("launcher-gone", gone);
      return () => sent.off("launcher-gone", gone);
    },
    observe: (signal, ignored) =>
      cells.quit.trace.get()?.record({ stage: "signal", signal, ignored }),
    requestQuit: () => host.app.quit(),
    isQuitting: () => desktopAdmission.quitInProgress,
  });
  const signals = { ...bridge, ready: vi.fn(bridge.ready) };
  const start = () =>
    startDesktop(base as never, done as never, signals, () => true);

  const dialog = vi.fn();
  const messageBox = vi.fn(async () => ({
    response: 0,
    checkboxChecked: false,
  }));
  const stderr: string[] = [];
  const run = () =>
    runPrimaryStartup({
      primaryInstanceLock: true,
      runtimeEnvironment: "preview",
      process: {
        argv: ["farol"],
        env: {},
        stderr: {
          write: (text: string) => stderr.push(text) > 0,
        } as NodeJS.Process["stderr"],
      },
      app: host.app,
      dialog: { showErrorBox: dialog, showMessageBox: messageBox },
      startupStage: (stage) => void log.push(`stage:${stage}`),
      traceStartupFailure: (code) =>
        cells.quit.trace.get()?.record({ stage: "startup-failed", code }),
      instance: done.instance as never,
      initialize: start,
      primaryStartup: {
        begin: (readiness) => void readiness.catch(() => {}),
      },
      closeStartupSplash: () => {
        real?.steps.closeStartupSplash();
        if (options.splashQuits) host.app.quit();
      },
      quitting: () => desktopAdmission.quitInProgress,
      desktopGoCore: cells.desk.goCore.get,
    });

  const receipt = async () =>
    JSON.parse(await readFile(path.join(root, "last-quit.json"), "utf8"));
  const marked = () =>
    stat(runMarkerPath(root)).then(
      () => true,
      () => false,
    );
  const trace = () => {
    try {
      return readFileSync(path.join(root, "quit-trace.jsonl"), "utf8");
    } catch {
      return "";
    }
  };
  return {
    cells,
    real,
    lostChat: done.lostChat,
    trace,
    core,
    /** The connector runs from here on, as the owner's start leaves it. */
    connects: () => scripted.link.start("start"),
    go: scripted.go,
    resumes,
    connectorStops,
    /** The first core is gone, and its process was seen to end. */
    lose: () => {
      lost[0]!();
      ended[0]!({ terminal: { exitCode: null, signal: "SIGKILL" } });
    },
    coreClose,
    operationLedger: done.operationLedger,
    retainedConversation: done.retainedConversation,
    signals,
    /** False when nobody listens: the system would end the process there. */
    signal: () => sent.emit("SIGTERM"),
    launcherGone: () => sent.emit("launcher-gone"),
    start,
    run,
    receipt,
    marked,
    dialog,
    messageBox,
    stderr,
  };
}

/** macOS, where closing the last window leaves the app running. */
function asMac(): void {
  const real = process.platform;
  Object.defineProperty(process, "platform", { value: "darwin" });
  onTestFinished(() => {
    Object.defineProperty(process, "platform", { value: real });
  });
}

/** The load of the selected task's page, which the test answers. */
function chatGptPage() {
  const answered = deferred<{ status: "opened" | "unreachable" }>();
  return {
    open: () => answered.promise,
    /** A disposed route closes its page, and the load ends unreachable. */
    dispose: () => answered.resolve({ status: "unreachable" }),
  };
}

const cleanQuit = async (f: ReturnType<typeof fixture>) => {
  await until(exited);
  expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
  expect(await f.marked()).toBe(false);
  expect(f.dialog).not.toHaveBeenCalled();
};

describe("a launch of the app while it is still being admitted", () => {
  it("shows the splash first, before admission begins", async () => {
    const ready = deferred();
    const admitted = deferred();
    host.state.readying = ready.promise;
    host.state.admitting = admitted.promise;
    const f = fixture({});
    const started = f.start();
    await idle();
    // Nothing that needs the lease runs before the splash.
    expect(host.state.log).toEqual([]);
    ready.resolve();
    await until(logged("admission"));
    expect(host.state.log.indexOf("splash")).toBeLessThan(
      host.state.log.indexOf("admission"),
    );
    expect(host.state.log).not.toContain("configuration");
    // No window can be opened before admission.
    expect(host.state.activates).toHaveLength(0);
    admitted.resolve();
    await started;
  });
});

describe("a signal between the run marker and the armed Quit", () => {
  it("skips Electron for an unconfirmed exit when the launcher dies during Quit", async () => {
    const window = deferred();
    const f = fixture({ window: window.promise, launcherWatched: true });
    const kill = vi.spyOn(process, "kill").mockReturnValue(true);
    onTestFinished(() => kill.mockRestore());
    const started = f.start();
    await until(logged("window"));
    host.app.quit();
    f.launcherGone();
    await vi.advanceTimersByTimeAsync(10_000);
    await until(() => f.trace().includes('"unconfirmed-exit"'));
    expect(exited()).toBe(false);
    window.resolve();
    await started;
    expect(await f.receipt()).toMatchObject({ drained: false });
    expect(await f.marked()).toBe(true);
    await vi.advanceTimersByTimeAsync(90_000);
    expect(kill).toHaveBeenCalledExactlyOnceWith(process.pid, "SIGKILL");
    f.signals.dispose();
  });

  it("kills once while admission is stalled before Quit is armed", async () => {
    const released = deferred();
    host.state.releasing = released.promise;
    const f = fixture({ launcherWatched: true });
    const kill = vi.spyOn(process, "kill").mockReturnValue(true);
    onTestFinished(() => kill.mockRestore());
    void f.start();
    await until(logged("marked"));
    f.launcherGone();
    await vi.advanceTimersByTimeAsync(89_999);
    expect(kill).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(kill).toHaveBeenCalledExactlyOnceWith(process.pid, "SIGKILL");
    await vi.advanceTimersByTimeAsync(90_000);
    expect(kill).toHaveBeenCalledOnce();
    expect(host.state.log).not.toContain("configuration");
    expect(host.state.log).not.toContain("core-starting");
    expect(host.state.log).not.toContain("window");
    expect(f.signals.ready).not.toHaveBeenCalled();
    expect(await f.marked()).toBe(true);
    await expect(f.receipt()).rejects.toThrow("ENOENT");
    expect(host.state.log).not.toContain("native-exit");
    f.signals.dispose();
  });

  it("drains once when the launcher dies during admission", async () => {
    const released = deferred();
    host.state.releasing = released.promise;
    const f = fixture({ launcherWatched: true });
    const kill = vi.spyOn(process, "kill").mockReturnValue(true);
    onTestFinished(() => kill.mockRestore());
    const started = f.start();
    await until(logged("marked"));
    expect(f.launcherGone()).toBe(true);
    expect(f.signal()).toBe(true);
    expect(f.signals.ready).not.toHaveBeenCalled();
    released.resolve();
    await started;
    await until(() => f.trace().includes('"drained-exit"'));
    await vi.advanceTimersByTimeAsync(90_500);
    expect(kill).toHaveBeenCalledExactlyOnceWith(process.pid, "SIGKILL");
    expect(exited()).toBe(false);
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
    expect(await f.marked()).toBe(false);
    await until(() => f.trace().includes('"launcher-gone"'));
    expect(f.trace()).toContain('"signal":"launcher-gone","ignored":false');
    expect(host.state.log).not.toContain("native-exit");
    expect(host.state.log).not.toContain("configuration");
    f.signals.dispose();
  });

  it("is remembered and becomes the ordinary Quit", async () => {
    const released = deferred();
    host.state.releasing = released.promise;
    const f = fixture();
    const started = f.start();
    await until(logged("marked"));
    expect(await f.marked()).toBe(true);
    expect(f.signal()).toBe(true);
    await idle();
    // Quit is not armed: nothing would drain or write the receipt.
    expect(f.signals.ready).not.toHaveBeenCalled();
    expect(host.state.log).not.toContain("native-exit");
    released.resolve();
    await started;
    await cleanQuit(f);
    expect(host.state.log).not.toContain("native-exit");
    expect(host.state.log).not.toContain("configuration");
    expect(host.state.log).not.toContain("core-starting");
  });

  it("ends a startup whose lease could not be released", async () => {
    const released = deferred();
    host.state.releasing = released.promise;
    const f = fixture();
    const started = f.start();
    await until(logged("marked"));
    expect(f.signal()).toBe(true);
    released.reject(new Error("STARTUP_PROMOTION_LEASE_RELEASE_FAILED"));
    await expect(started).rejects.toThrow("RELEASE_FAILED");
    expect(host.state.log).toContain("native-exit");
    expect(await f.marked()).toBe(true);
  });

  it("leaves a signal before the marker to the system", async () => {
    const admitted = deferred();
    host.state.admitting = admitted.promise;
    const f = fixture();
    const started = f.start();
    await until(logged("admission"));
    expect(f.signal()).toBe(false);
    admitted.resolve();
    await started;
  });

  it("drains a signal while the window load hangs", async () => {
    const window = deferred();
    const f = fixture({ window: window.promise });
    const started = f.start();
    await until(logged("window"));
    expect(f.signal()).toBe(true);
    window.resolve();
    await started;
    await cleanQuit(f);
  });
});

describe("Quit during startup", () => {
  it("drains a Quit from the menu while the window load hangs", async () => {
    const window = deferred();
    const f = fixture({ window: window.promise });
    const started = f.start();
    await until(logged("window"));
    host.app.quit();
    await idle();
    expect(host.state.log).not.toContain("native-exit");
    expect(f.coreClose).not.toHaveBeenCalled();
    // The window load answers inside the preparation budget.
    window.resolve();
    await started;
    await until(exited);
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
    expect(await f.marked()).toBe(false);
    expect(f.coreClose).toHaveBeenCalledOnce();
    expect(f.resumes).toEqual([]);
  });

  // The ledger of one-shot operations hangs on the same two steps of the Quit
  // assembly as the live tasks: the claim and the save closer before the core.
  it("permits no Send after the claim and closes the core only behind a pending write", async () => {
    const window = deferred();
    const stored = deferred<never>();
    const ledger = ledgerBridge({ acknowledge: () => stored.promise });
    const f = fixture({ window: window.promise, ledger });
    const started = f.start();
    await until(logged("window"));
    void f.operationLedger.acknowledge("operation");
    host.app.quit();
    expect(f.operationLedger.open()).toBe(false);
    window.resolve();
    await started;
    await idle();
    expect(f.coreClose).not.toHaveBeenCalled();
    stored.resolve({ status: "done", value: {} } as never);
    await until(exited);
    expect(f.coreClose).toHaveBeenCalledOnce();
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
  });

  // The page of a one-shot task goes with its route; the task still ends and
  // writes its records before the conversation and the ledger close.
  it("keeps the record of a task that ends after its route is disposed", async () => {
    const window = deferred();
    const disposed = deferred();
    const ledger = ledgerBridge();
    const kept = {
      status: "done",
      value: {
        view: "review_required",
        continuity: "review_required",
        refusal: "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
      },
    } as const;
    const record = {
      recover: vi.fn(async () => kept),
      remove: vi.fn(async () => kept),
    };
    // The one command that finishes the task keeps its conversation.
    const finish = vi.fn(async (_keep: boolean) => kept);
    const f = fixture({
      window: window.promise,
      ledger,
      record,
      disposeRoutes: () => disposed.resolve(),
    });
    const started = f.start();
    await until(logged("window"));
    void f.operationLedger.operation(
      async () => {
        await disposed.promise;
        await new Promise((resolve) => setTimeout(resolve, 300));
        await f.retainedConversation.retain("outcome_unknown", finish);
        await f.operationLedger.acknowledge("operation");
      },
      () => {},
    );
    host.app.quit();
    window.resolve();
    await started;
    await idle();
    expect(f.coreClose).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(300);
    await until(exited);
    expect(finish).toHaveBeenCalledExactlyOnceWith(true);
    expect(ledger.acknowledge).toHaveBeenCalledOnce();
    expect(f.coreClose).toHaveBeenCalledOnce();
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
  });

  it.each([
    ["a clean", false],
    ["an unclean", true],
  ])(
    "gives the core start up at once and judges the marker after %s previous run",
    async (_, unclean) => {
      if (unclean)
        await leaveRunMarker(root, {
          pid: 2_147_000_000,
          now: 0,
          bootTime: null,
          processStart: null,
        });
      const core = deferred<unknown>();
      const f = fixture({ core: core.promise });
      f.run();
      await until(logged("core-starting"));
      // What the real start answers once nothing is left of a given up one.
      host.state.abandon!.addEventListener("abort", () => core.resolve(null));
      host.app.quit();
      // No time of the drain's budget passes.
      await until(exited);
      // An unclean previous run stays so: no core ever excluded its owners.
      expect(await f.receipt()).toMatchObject({
        drained: !unclean,
        unconfirmed: unclean ? ["startup"] : [],
      });
      expect(await f.marked()).toBe(unclean);
      expect(host.state.log).not.toContain("window");
      expect(f.dialog).not.toHaveBeenCalled();
      expect(f.stderr).toEqual([]);
    },
  );

  it("closes a Go core that finishes opening during Quit exactly once", async () => {
    const core = deferred<unknown>();
    const f = fixture({ core: core.promise });
    f.run();
    await until(logged("core-starting"));
    host.app.quit();
    await idle();
    expect(host.state.log).not.toContain("native-exit");
    expect(exited()).toBe(false);
    core.resolve(f.core);
    await until(exited);
    expect(f.coreClose).toHaveBeenCalledOnce();
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
    expect(await f.marked()).toBe(false);
    for (const later of [
      "connector-runtime",
      "window",
      "core-abort",
      "stage:startup-complete",
    ])
      expect(host.state.log).not.toContain(later);
    expect(f.dialog).not.toHaveBeenCalled();
    expect(f.stderr).toEqual([]);
  });

  it("exits unconfirmed within the budget when the step never settles", async () => {
    const f = fixture({ core: new Promise(() => {}) });
    f.run();
    await until(logged("core-starting"));
    host.app.quit();
    await vi.advanceTimersByTimeAsync(9_999);
    await idle();
    expect(exited()).toBe(false);
    await vi.advanceTimersByTimeAsync(1);
    await until(exited);
    expect(host.state.log.at(-1)).toBe("exit:0");
    expect(await f.receipt()).toMatchObject({
      drained: false,
      unconfirmed: ["preparation", "startup"],
    });
    expect(await f.marked()).toBe(true);
  });

  it("does nothing new on a second Quit during the wait", async () => {
    const window = deferred();
    const f = fixture({ window: window.promise });
    const started = f.start();
    await until(logged("window"));
    host.app.quit();
    await idle();
    const before = [...host.state.log];
    host.app.quit();
    host.state.menuQuit!();
    await idle();
    expect(host.state.log).toEqual(before);
    window.resolve();
    await started;
    await until(exited);
    expect(f.coreClose).toHaveBeenCalledOnce();
  });

  it("shows no dialog when startup throws after Quit began", async () => {
    const core = deferred<unknown>();
    const f = fixture({ core: core.promise });
    f.run();
    await until(logged("core-starting"));
    host.app.quit();
    core.reject(new Error("GO_CORE_FAILURE"));
    await until(exited);
    expect(f.dialog).not.toHaveBeenCalled();
    expect(f.stderr).toEqual([]);
    expect(host.state.log).not.toContain("exit:1");
    expect(await f.receipt()).toMatchObject({
      drained: false,
      unconfirmed: ["startup"],
    });
    expect(await f.marked()).toBe(true);
  });

  it("resumes nothing when Quit arrives after the window, before startup ends", async () => {
    const told = deferred();
    const f = fixture({ told: told.promise });
    const started = f.start();
    await until(logged("told"));
    expect(f.signals.ready).toHaveBeenCalledOnce();
    host.state.menuQuit!();
    told.resolve();
    await started;
    await until(exited);
    await idle();
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
    expect(host.state.log).toContain("dispose-menu-bar");
    expect(host.state.log).not.toContain("transport-watch");
    expect(
      host.state.log.filter((entry) => entry.startsWith("stage:connector-")),
    ).toEqual([]);
  });

  it("drains a Quit after startup as it always did", async () => {
    const f = fixture();
    await f.start();
    expect(f.signals.ready).toHaveBeenCalledOnce();
    // The launch resume runs when no Quit arrived.
    await until(logged("transport-watch"));
    expect(host.state.log).toContain("stage:connector-resume-skipped");
    host.app.quit();
    // Without a step in flight nothing is waited for before collection.
    await until(exited);
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
    expect(await f.marked()).toBe(false);
    expect(f.coreClose).toHaveBeenCalledOnce();
    expect(host.state.log).toContain("dispose-menu-bar");
  });

  it("keeps quiet about a step that fails during Quit but traces its code", async () => {
    const core = deferred<unknown>();
    const f = fixture({ core: core.promise });
    f.run();
    await until(logged("core-starting"));
    host.app.quit();
    core.reject(new Error("GO_CORE_FAILURE"));
    await until(exited);
    await until(() => f.trace().includes('"startup-failed"'));
    expect(f.trace()).toMatch(
      /"stage":"startup-failed","code":"GO_CORE_FAILURE"/u,
    );
    expect(f.stderr).toEqual([]);
  });

  it("reports a core failure once when closing the splash quits the app", async () => {
    const core = deferred<unknown>();
    const f = fixture({ core: core.promise, splashQuits: true });
    f.run();
    await until(logged("core-starting"));
    core.reject(new Error("GO_CORE_FAILURE"));
    await until(exited);
    // The failure's exit comes first, ahead of the Quit the splash began.
    const exits = () =>
      host.state.log.filter((entry) => entry.startsWith("exit:"));
    expect(exits()[0]).toBe("exit:1");
    expect(await f.marked()).toBe(true);
    await until(() => exits().length === 2);
    expect(f.stderr).toHaveLength(1);
    expect(f.stderr[0]).toContain("FAROL_STARTUP_FAILURE:GO_CORE_FAILURE");
    expect(await f.receipt()).toMatchObject({
      drained: false,
      unconfirmed: ["startup"],
    });
    expect(await f.marked()).toBe(true);
  });

  it("keeps the marker when the local runtime start fails during Quit", async () => {
    const runtime = deferred<"ready">();
    const f = fixture({ runtime: runtime.promise });
    const started = f.start().catch((error: unknown) => error);
    await until(logged("runtime"));
    host.app.quit();
    await idle();
    runtime.reject(new Error("DESKTOP_RESOURCES_CHANGED"));
    await started;
    await until(exited);
    expect(await f.receipt()).toMatchObject({
      drained: false,
      unconfirmed: ["startup"],
    });
    expect(await f.marked()).toBe(true);
    expect(host.state.log).not.toContain("window");
  });

  it("waits out a startup cleanup that rejects during Quit, then keeps the marker", async () => {
    const cleanup = deferred();
    host.state.cleanup = cleanup.promise;
    const f = fixture();
    const started = f.start();
    await until(logged("staging-cleanup"));
    host.app.quit();
    await idle();
    cleanup.reject(new Error("ATTACHMENT_STAGING_UNSAFE"));
    await started;
    await until(exited);
    expect(await f.receipt()).toMatchObject({
      drained: false,
      unconfirmed: ["attachment-staging"],
    });
    expect(await f.marked()).toBe(true);
    expect(host.state.log).not.toContain("window");
  });

  it("starts after a rejecting cleanup and no Quit, and reports it at Quit", async () => {
    host.state.cleanup = Promise.reject(new Error("ATTACHMENT_STAGING_UNSAFE"));
    host.state.cleanup.catch(() => {});
    const f = fixture();
    await f.start();
    expect(host.state.log).toContain("window");
    expect(f.signals.ready).toHaveBeenCalledOnce();
    host.app.quit();
    await until(exited);
    expect(await f.receipt()).toMatchObject({
      drained: false,
      unconfirmed: ["attachment-staging"],
    });
  });

  it.each([
    ["an unclean", true],
    ["a clean", false],
  ])(
    "judges the marker of a Quit during configuration after %s previous run",
    async (_, unclean) => {
      // A dead process left its marker: its owners are not proven excluded
      // until this run's core starts.
      if (unclean)
        await leaveRunMarker(root, {
          pid: 2_147_000_000,
          now: 0,
          bootTime: null,
          processStart: null,
        });
      const configuring = deferred();
      host.state.configuring = configuring.promise;
      const f = fixture();
      const started = f.start();
      await until(logged("configuration"));
      host.app.quit();
      await idle();
      configuring.resolve();
      await started;
      await until(exited);
      expect(host.state.log).not.toContain("core-starting");
      expect(await f.receipt()).toMatchObject({
        drained: !unclean,
        unconfirmed: unclean ? ["startup"] : [],
      });
      expect(await f.marked()).toBe(unclean);
    },
  );
});

// The page comes from chatgpt.com. The window, the rest of startup and a Quit
// go on without it.
describe("a ChatGPT page that loads slowly or not at all", () => {
  it("does not hold startup: a page that takes 30 s", async () => {
    const f = fixture({
      page: () =>
        new Promise((resolve) =>
          setTimeout(() => resolve({ status: "opened" }), 30_000),
        ),
    });
    f.run();
    await until(logged("stage:startup-complete"));
    const { log } = host.state;
    for (const done of [
      "show",
      "splash-closed",
      "transport-watch",
      "stage:connector-resume-skipped",
    ])
      expect(log).toContain(done);
    expect(f.signals.ready).toHaveBeenCalledOnce();
    expect(f.cells.view.presentationReady.get()).toBe(true);
    // The displays were followed before the window could be moved.
    expect(log.indexOf("display-removed")).toBeLessThan(log.indexOf("show"));
    expect(log).not.toContain("page:ready");
    expect(log).not.toContain("background-open");

    await vi.advanceTimersByTimeAsync(30_000);
    await until(logged("background-open"));
    expect(log).toContain("page:ready");
    expect(f.real!.observe).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ taskId: "task-1" }),
      { window: "opened" },
    );
    expect(f.real!.shown).toHaveLength(1);
  });

  it("follows a display change while the page loads", async () => {
    const at = (id: number, x: number) => ({
      id,
      internal: false,
      workArea: { x, y: 0, width: 1440, height: 900 },
    });
    const displays = [at(1, 0), at(2, 2000)];
    const f = fixture({ page: chatGptPage().open, displays });
    f.run();
    await until(logged("stage:startup-complete"));
    expect(f.real!.placed.at(-1)).toBeGreaterThanOrEqual(2000);
    displays.pop();
    for (const moved of host.state.moved) moved();
    expect(f.real!.placed.at(-1)).toBeLessThan(1440);
  });

  it("answers the menu while the page loads", async () => {
    const f = fixture({ page: chatGptPage().open });
    f.run();
    await until(logged("stage:startup-complete"));
    f.real!.requestSettings();
    await idle();
    expect(f.real!.actions).toEqual(["open-settings"]);
  });

  it.each([
    ["a clean previous run", false],
    ["an unclean previous run", true],
  ])(
    "quits cleanly over a page that never answers, after %s",
    async (_, unclean) => {
      if (unclean)
        await leaveRunMarker(root, {
          pid: 2_147_000_000,
          now: 0,
          bootTime: 1_000,
          processStart: null,
        });
      const page = chatGptPage();
      const f = fixture({ page: page.open, disposeRoutes: page.dispose });
      const resume = vi.spyOn(f.core.connection, "resume");
      f.run();
      await until(logged("stage:startup-complete"));
      expect(resume).toHaveBeenCalledExactlyOnceWith(
        expect.objectContaining({
          launch: expect.objectContaining({ previousRunClean: !unclean }),
        }),
      );
      host.app.quit();
      await cleanQuit(f);
      expect(f.coreClose).toHaveBeenCalledOnce();
      // A page that Quit cut off has not failed its task.
      expect(f.real!.observe).not.toHaveBeenCalled();
      expect(host.state.log).not.toContain("page:failed");
      expect(host.state.log).not.toContain("background-open");
    },
  );

  // On macOS the app outlives its window; only Quit ends it.
  it("lets the owner close the window meanwhile and reopen it", async () => {
    asMac();
    const told = deferred();
    const page = chatGptPage();
    const f = fixture({ page: page.open, told: told.promise });
    f.run();
    // Shown, while startup still has its last steps to run.
    await until(logged("told"));
    f.real!.shown[0]!.close();
    told.resolve();
    await until(logged("stage:startup-complete"));
    expect(exited()).toBe(false);
    expect(host.state.log).not.toContain("native-exit");
    expect(f.messageBox).not.toHaveBeenCalled();
    expect(f.stderr.join("")).toContain("primary-started");
    // The Dock opens a new window at once, not after the old page's load.
    for (const activate of host.state.activates) activate();
    await until(() => f.real!.shown.length === 2);
    f.real!.shown[1]!.close();
    await idle();
    expect(host.state.log).not.toContain("native-exit");
    expect(exited()).toBe(false);
    host.app.quit();
    await cleanQuit(f);
  });
});

describe("Quit at each step of startup", () => {
  it("ends the app at once while it is still being admitted", async () => {
    const admitted = deferred();
    host.state.admitting = admitted.promise;
    const f = fixture({ page: chatGptPage().open });
    void f.start();
    await until(logged("admission"));
    host.app.quit();
    // Quit is not armed yet: nothing is owned, and nothing has been written.
    expect(host.state.log).toContain("native-exit");
    expect(await f.marked()).toBe(false);
  });

  it.each([
    ["the configuration is opened", "configuration"],
    ["the engine starts", "core-starting"],
    ["the local runtime starts", "runtime"],
    ["the shell document loads", "shell-load"],
    ["the ChatGPT page loads", "stage:startup-complete"],
  ])("is an ordinary clean Quit while %s", async (_, step) => {
    const gate = deferred();
    const page = chatGptPage();
    if (step === "configuration") host.state.configuring = gate.promise;
    const core = deferred<unknown>();
    const runtime = deferred<"ready">();
    const real = step === "shell-load" || step === "stage:startup-complete";
    const f = fixture({
      ...(step === "core-starting" ? { core: core.promise } : {}),
      ...(step === "runtime" ? { runtime: runtime.promise } : {}),
      ...(real ? { page: page.open, disposeRoutes: page.dispose } : {}),
      ...(step === "shell-load" ? { shell: gate.promise } : {}),
    });
    f.run();
    await until(logged(step));
    host.app.quit();
    await idle();
    gate.resolve();
    core.resolve(f.core);
    runtime.resolve("ready");
    await cleanQuit(f);
    expect(host.state.log).not.toContain("native-exit");
  });
});

describe("a Dock icon that cannot be read", () => {
  it("still reaches admission, which starts as usual", async () => {
    asMac();
    const f = fixture({
      icon: () => {
        throw new Error("BRAND_IMAGE_UNREADABLE");
      },
    });
    await f.start();
    const { log } = host.state;
    expect(log).toContain("splash");
    expect(log).toContain("admission");
    expect(log).toContain("window");
  });
});

describe("a refused admission", () => {
  it.each([
    ["STARTUP_PROMOTION_BUSY", 0],
    ["STARTUP_PROMOTION_LEASE_LOST", 1],
  ])("opens nothing after %s", async (code, notices) => {
    asMac();
    const ready = host.app.isReady;
    host.app.isReady = () => true;
    onTestFinished(() => void (host.app.isReady = ready));
    const refused = Promise.reject(new Error(code));
    refused.catch(() => {});
    host.state.admitting = refused;
    const f = fixture({ page: chatGptPage().open });
    f.run();
    await until(exited);
    const { log } = host.state;
    // The splash was there, and is gone before the failure is shown.
    expect(log.indexOf("splash")).toBeLessThan(log.indexOf("admission"));
    expect(log).toContain("splash-closed");
    expect(host.state.windows.size).toBe(0);
    expect(f.messageBox).toHaveBeenCalledTimes(notices);
    expect(log).toContain("exit:1");
    for (const never of ["native-exit", "configuration", "show", "shell-load"])
      expect(log).not.toContain(never);
  });
});

// What the owner had stopped may still be saved as running by a run that did not
// end cleanly. The settings outlive the clean run after it, so that run ends it.
describe("a start after an unclean run", () => {
  const unclean = () =>
    leaveRunMarker(root, {
      pid: 2_147_000_000,
      now: 0,
      bootTime: null,
      processStart: null,
    });
  const quits = async (f: ReturnType<typeof fixture>, drained: boolean) => {
    host.app.quit();
    await until(exited);
    expect(await f.receipt()).toMatchObject({ drained });
    // The marker is what makes the start after this one an unclean one.
    expect(await f.marked()).toBe(!drained);
  };

  it("stops the connection as the owner would and then quits cleanly", async () => {
    await unclean();
    const f = fixture();
    await f.start();
    await until(logged("transport-watch"));
    expect(host.state.log).toContain("connector-stop:renewed");
    expect(f.resumes).toMatchObject([
      { launch: { previousRunClean: false, mayStart: true } },
    ]);
    await quits(f, true);
  });

  it("hands the unclean run on where that Stop is not done", async () => {
    await unclean();
    const f = fixture({ stops: "unknown" });
    await f.start();
    await until(logged("transport-watch"));
    await quits(f, false);
  });

  it("leaves that Stop to a Quit that comes before it", async () => {
    await unclean();
    const window = deferred();
    const f = fixture({ window: window.promise });
    const started = f.start();
    await until(logged("window"));
    host.app.quit();
    window.resolve();
    await started;
    await quits(f, true);
    expect(
      host.state.log.filter((entry) => entry.startsWith("connector-stop:")),
    ).toEqual(["connector-stop:renewed", "connector-stop:quit"]);
  });
});

describe("a core that is lost", () => {
  const settled = () =>
    host.state.log.filter((entry) => entry === "transport-watch").length === 2;

  it("is replaced through the owners of this run", async () => {
    const ledger = ledgerBridge();
    const unanswered = [{ kind: "remove", now: "n", input: "{}" }];
    const f = fixture({
      ledger,
      unanswered,
    });
    await f.start();
    await until(logged("transport-watch"));
    await f.connects();
    const from = host.state.log.length;
    f.cells.chatTask.readonlyTask.set({} as never);
    f.cells.chat.directStart.set({} as never);
    f.cells.chat.readonlyConversation.set({ operationId: "sent" } as never);
    f.lose();
    expect(f.cells.run.engine.get()).toBe("restarting");
    await until(settled);
    expect(f.cells.run.engine.get()).toBe("restarted");
    expect(f.cells.run.engineRestarts.get()).toBe(1);
    // It compares what the lost one left open with what is saved.
    expect(host.state.unanswered).toBe(unanswered);
    // Nothing was saved before the first; the next is named what it showed.
    expect(host.state.computers).toEqual([undefined, "shown"]);
    expect(
      host.state.log.slice(from).filter((entry) => !entry.startsWith("stage:")),
    ).toEqual([
      "browser-withdrawn",
      "connector-reset",
      "core-discard",
      // Whatever the first start was, this one is a fresh one.
      "core-again:true",
      "settings-again",
      "told",
      "staging-cleanup",
      "task-state",
      "context",
      // The launch, which makes sure of the facts once more.
      "told",
      "transport-watch",
    ]);
    // Once for each engine.
    expect(ledger.recover).toHaveBeenCalledTimes(2);
    expect(f.cells.chatTask.readonlyTask.get()).toBeNull();
    expect(f.cells.chat.directStart.get()).toBeNull();
    expect(f.cells.chat.readonlyConversation.get()).toBeNull();
    // It may have been sent: its commands are answered as unknown, not refused.
    expect(
      f.lostChat.answer({
        kind: "chatgpt.ack-readonly-conversation",
        operationId: "sent",
      } as never),
    ).not.toBeNull();
    // Only this engine is told that it takes the place of a lost one.
    expect(f.resumes).toHaveLength(2);
    expect(f.resumes[0]).not.toHaveProperty("launch.successor");
    expect(f.resumes[1]).toMatchObject({
      launch: {
        mayStart: true,
        successor: true,
        // What the lost engine started of a lost connector counts on.
        restarts: [{ atMillis: "1" }],
      },
    });
  });

  it("counts the start that the clean run before allows, where none ran", async () => {
    const f = fixture();
    await f.start();
    await until(logged("transport-watch"));
    f.lose();
    await until(settled);
    expect(f.resumes[1]).toMatchObject({
      launch: { mayStart: true, previousRunClean: true, successor: true },
    });
    expect(host.state.log).not.toContain("connector-stop:renewed");
    expect(host.state.unanswered).toEqual([]);
    // Each engine is asked to recover, once.
    expect(host.state.log.filter((entry) => entry === "context")).toHaveLength(
      2,
    );
  });

  // Only what ran in this run of the app, and was not stopped since, is given
  // back after an unclean one; also where its client was just being recovered.
  it.each([
    ["whose client is recovered", false, true],
    ["that the owner stopped", true, false],
  ])(
    "gives back after an unclean run a connector %s",
    async (_, stopped, gives) => {
      await leaveRunMarker(root, {
        pid: 2_147_000_000,
        now: 0,
        bootTime: null,
        processStart: null,
      });
      const f = fixture();
      await f.start();
      await until(logged("transport-watch"));
      await f.connects();
      if (stopped) await f.core.connection.stop("owner");
      f.go.running = false;
      await f.core.connection.read();
      f.lose();
      await until(settled);
      expect(f.resumes[1]).toMatchObject({
        launch: { previousRunClean: false, mayStart: true },
      });
      const launch = (f.resumes[1] as { launch: object }).launch;
      expect("successor" in launch).toBe(gives);
    },
  );

  // The next engine reads a connector that still runs from the settings, so it
  // is given a Stop of its own before it may give anything back.
  it.each([
    ["done", undefined, true],
    ["not done", "unknown", false],
  ] as const)(
    "is asked for the owner's lost Stop, which is %s",
    async (_, stops, answered) => {
      const f = fixture({
        ...(stops ? { stops } : {}),
      });
      await f.start();
      await until(logged("transport-watch"));
      await f.connects();
      await f.connectorStops.around({ kind: "connector.stop" }, async () => ({
        ok: false,
        error: "CONNECTOR_STOP_UNCONFIRMED",
        snapshot: { status: "error" } as never,
      }));
      f.lose();
      await until(settled);
      expect(
        host.state.log.filter((entry) => entry === "connector-stop:renewed"),
      ).toHaveLength(1);
      expect(f.resumes[1]).toMatchObject({
        launch: { mayStart: answered, previousRunClean: answered },
      });
      if (!answered)
        expect(f.resumes[1]).not.toHaveProperty("launch.successor");
      host.app.quit();
      await until(exited);
      expect(await f.receipt()).toMatchObject(
        answered
          ? { drained: true, unconfirmed: [] }
          : { drained: false, unconfirmed: ["connector"] },
      );
      expect(await f.marked()).toBe(!answered);
    },
  );

  it("gives a recovery up with its engine, which then reaches no other", async () => {
    const ledger = ledgerBridge();
    const f = fixture({ ledger });
    await f.start();
    await until(logged("transport-watch"));
    const held = deferred();
    void f.operationLedger.operation(
      () => held.promise,
      () => {},
    );
    let ended!: (end: { terminal: object }) => void;
    host.state.core = Promise.resolve({
      ...f.core,
      onLost: () => {},
      onEnded: (listener: typeof ended) => (ended = listener),
      discard: async () => {
        host.state.log.push("next-discard");
        ended({ terminal: { exitCode: 0, signal: null } });
      },
    });
    f.lose();
    await until(logged("settings-again"));
    await idle();
    await vi.advanceTimersByTimeAsync(60_000);
    await until(logged("next-discard"));
    await idle();
    const kept = {} as never;
    f.cells.recovery.task.set(kept);
    held.resolve();
    await idle();
    // That of startup, and none since.
    expect(ledger.recover).toHaveBeenCalledTimes(1);
    expect(f.cells.recovery.task.get()).toBe(kept);
    expect(host.state.log.filter((e) => e === "staging-cleanup")).toHaveLength(
      1,
    );
    expect(f.cells.run.engine.get()).toBe("restarting");
  });

  it("gives the start of the next engine up at once when Quit comes", async () => {
    const f = fixture();
    await f.start();
    await until(logged("transport-watch"));
    const next = deferred<unknown>();
    host.state.core = next.promise;
    f.lose();
    await until(logged("core-again:true"));
    host.state.abandon!.addEventListener("abort", () => next.resolve(null));
    host.app.quit();
    // No time of the drain's budget passes.
    await until(exited);
    expect(host.state.log).not.toContain("settings-again");
    // Without a successor the lost engine is the one Quit closes.
    expect(f.coreClose).toHaveBeenCalledOnce();
  });

  it("leaves one engine to a Quit that comes while the next one starts", async () => {
    const f = fixture();
    await f.start();
    await until(logged("transport-watch"));
    const next = deferred<unknown>();
    host.state.core = next.promise;
    f.lose();
    await until(logged("core-again:true"));
    host.app.quit();
    await idle();
    expect(exited()).toBe(false);
    const close = vi.fn(async () => {});
    next.resolve({ ...f.core, close });
    await until(exited);
    expect(close).toHaveBeenCalledOnce();
    expect(f.coreClose).not.toHaveBeenCalled();
    expect(host.state.log).not.toContain("settings-again");
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
    expect(await f.marked()).toBe(false);
  });
});
