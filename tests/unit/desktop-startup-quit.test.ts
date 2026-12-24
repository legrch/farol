import { readFileSync } from "node:fs";
import { mkdtemp, readFile, rm, stat } from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { performance } from "node:perf_hooks";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { startDesktop } from "../../apps/desktop/boot/startup";
import { runPrimaryStartup } from "../../apps/desktop/host/primary";
import { hostCells } from "../../apps/desktop/host/state";
import {
  runMarkerPath,
  writeRunMarker,
} from "../../src/apps/desktop/run-marker";
import {
  createOperationLedger,
  type LedgerBridge,
} from "../../apps/desktop/chat/ledger";
import {
  createRetainedConversation,
  type RetainedBridge,
} from "../../apps/desktop/chat/retained";
import { ledgerBridge } from "../support/ledger";
import { done as answered, preparedBridge } from "../support/prepared";
import { createPreparedTasks } from "../../apps/desktop/chat/prepared";
import { openAdmission, openFacts } from "../support/desktop-admission";
import { createLostChat } from "../../apps/desktop/chat/lost";
import { createConnectorStops } from "../../apps/desktop/connector/stops";
import { engineDown } from "../../src/pkg/ipc/runtime";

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
    cleanup: Promise.resolve() as Promise<void>,
    configuring: Promise.resolve() as Promise<void>,
    connected: false,
    readying: Promise.resolve() as Promise<void>,
    activates: [] as (() => void)[],
    splashes: 0,
  };
  const app = {
    on: (event: string, listener: (value: QuitEvent) => void) => {
      if (event === "before-quit") state.listeners.push(listener);
      if (event === "activate")
        state.activates.push(listener as unknown as () => void);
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
  return { state, app };
});

vi.mock("electron", () => {
  const store = { flushStorageData: () => {}, cookies: { flushStore() {} } };
  return {
    app: host.app,
    screen: { on: () => {} },
    session: { defaultSession: store, fromPartition: () => store },
    BrowserWindow: class {},
    dialog: {},
  };
});
vi.mock("original-fs", async () => ({
  promises: (await import("node:fs")).promises,
}));
vi.mock("../../apps/desktop/update/host", () => ({
  withInstalledStartupFence: (
    ...args: [
      unknown,
      unknown,
      unknown,
      unknown,
      (update: null, verify: () => Promise<boolean>, lease: object) => unknown,
    ]
  ) => args[4](null, async () => true, {}),
}));
vi.mock("../../apps/desktop/configuration/service", () => ({
  createConfigurationService: () => ({
    initialize: async () => {
      host.state.log.push("configuration");
      await host.state.configuring;
    },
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
        computer: { pendingEdit: null },
      },
    }),
    captureLiveAttachment: async () => ({ ok: true }),
    attachDocuments: () => {},
    replaceDocuments: async () => void host.state.log.push("settings-again"),
    // Go settles the connector key at launch; there is none.
    custody: async () => ({ answer: { status: "done", stored: false } }),
  }),
}));
// Admission after an unclean run reads the saved settings and moves the old
// history aside; neither is what these cases are about.
vi.mock("../../apps/desktop/configuration/product", async (original) => ({
  ...(await original<object>()),
  ProductSettingsStore: class {
    loadExisting = async () => ({});
  },
}));
vi.mock("../../apps/desktop/recovery/admission", async (original) => ({
  ...(await original<object>()),
  preserveFreshStartHistory: async () => {},
}));
vi.mock("../../apps/desktop/core/start", () => ({
  startGoCore: (ports: {
    watch?: { spawning(): void };
    freshStartup(): boolean;
  }) => {
    host.state.log.push(
      ports.watch ? `core-again:${ports.freshStartup()}` : "core-starting",
    );
    ports.watch?.spawning();
    return host.state.core;
  },
}));
// The lease is a lock of macOS; nobody holds one here.
vi.mock("../../apps/desktop/update/lease", async (original) => ({
  ...(await original<object>()),
  isPromotionLeaseHeldSync: () => false,
}));
vi.mock("../../apps/desktop/runtime/endpoint", () => ({
  openModelEndpoint: async () => void host.state.log.push("model-endpoint"),
}));
vi.mock("../../apps/desktop/connector/remote", () => ({
  SecureMcpConnectorRuntime: class {
    constructor() {
      host.state.log.push("connector-runtime");
    }
    isRunning() {
      return host.state.connected;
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
  host.state.userData = root;
  host.state.menuQuit = null;
  host.state.cleanup = Promise.resolve();
  host.state.configuring = Promise.resolve();
  host.state.connected = false;
  host.state.readying = Promise.resolve();
  host.state.activates = [];
  host.state.splashes = 0;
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
  // The Quit trace may still be writing its last line.
  await rm(root, { recursive: true, force: true, maxRetries: 5 });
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

function fixture(
  options: Readonly<{
    core?: Promise<unknown>;
    window?: Promise<void>;
    drift?: Promise<boolean>;
    /** The local runtime start, which rejects when its recheck is refused. */
    runtime?: Promise<"ready">;
    /** The splash is the only window, so closing it quits the app. */
    splashQuits?: boolean;
    /** The Go ledger of one-shot ChatGPT operations. */
    ledger?: LedgerBridge;
    /** Go's saved ChatGPT conversation. */
    record?: RetainedBridge;
    disposeRoutes?: () => void;
    /** What Go answers to a Stop of the connector. */
    stops?: "unknown";
  }> = {},
) {
  const { log } = host.state;
  const coreClose = vi.fn(async () => void log.push("core-close"));
  const lost: (() => void)[] = [];
  const ended: ((end: { terminal: object }) => void)[] = [];
  const resumes: unknown[] = [];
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
    documents: {},
    connection: {
      seen: undefined,
      resume: async (signal: unknown) => {
        resumes.push(signal);
        return { status: "done", answer: { outcome: "skipped" } };
      },
      stop: async (kind: string) => {
        log.push(`connector-stop:${kind}`);
        return { status: options.stops ?? "done" };
      },
    },
  };
  host.state.core = options.core ?? Promise.resolve(core);
  const cells = hostCells("");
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
    parts: { announceDrainedQuit: () => false },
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
    engineRestart: () => cells.run.engine.get() === "restarting",
    engineDown: () => engineDown(cells.run.engine.get()),
  } as never);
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
    () => false,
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
    desktopFacts: openFacts(),
    openDesktopFacts: async () => {
      log.push("facts");
      return true;
    },
    instance: () => ({
      listenForSecondInstance: () => {},
      isPrimaryReady: () =>
        !desktopAdmission.quitInProgress && cells.view.window.get() === null,
    }),
    installedUpdates: {
      resources: () => ({ executable: "app", recheck: async () => {} }),
      close: async () => void log.push("updater-close"),
      stopTimer: () => {},
      initialize: opened("update-check"),
      quitPreparation: { prepare: async () => ({ status: "skipped" }) },
    },
    startupStage: (stage: string) => void log.push(`stage:${stage}`),
    showStartupSplash: () => void (host.state.splashes += 1),
    desktopBrandImage: () => ({}),
    operationsStore: () => ({ record: () => {}, snapshot: async () => ({}) }),
    openedOperationsStore: () => undefined,
    connectorHost: connector,
    reportOwnedBackendLifecycle: () => {},
    reportQualificationObservation: () => {},
    createManagedChatGptRoute: () => ({ dispose: () => {} }),
    codexHostProcessHomePath: async () => root,
    contextHost: {
      routeB: { get: () => null, set: () => {} },
      fenceRecorded: async () => false,
      leaveContextStore: () => {},
      initializeCodexContextController: opened("context"),
      reconcileContextAfterRestart: opened("reconcile"),
      forgetController: () => void log.push("controller-forgotten"),
      replaceRouteTurns: () => void log.push("turns-replaced"),
      initializeRouteBRuntime: opened("route-b"),
    },
    bridge: {
      relay: { get: () => null, set: () => {} },
      initializeCallerRelay: opened("caller-relay"),
    },
    modelHost: { syntheticModelTurnHandler: () => {} },
    chatGptWindowPresentationOption: () => ({}),
    signInChatGptSurfaceFactory: () => ({}),
    recordChatGptSignInOutcome: () => {},
    chatGptSignInBlocked: { current: () => null },
    applyLayout: () => {},
    chatGptJournalObservation: () => ({}),
    liveTaskRegistry: {},
    initializeLiveTaskState: opened("task-state"),
    recoverProductAgentExpiry: async () => {},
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
    stopTaskAdmission: () => {},
    closeLiveTaskSaves: async () => {},
    operationLedger,
    preparedTasks: createPreparedTasks(
      () => prepared,
      operationLedger,
      cells.chatTask.stagingCleanups,
    ),
    retainedConversation: createRetainedConversation(
      () => options.record ?? null,
    ),
    disposeChatGptRoutes: options.disposeRoutes ?? (() => {}),
    disposeTaskViews: () => {},
    stopRuntime: () => {},
    selectedVisibleTestPlacement: () => ({ bounds: {} }),
    withdrawDriftedWorkspaceChecksAtLaunch: async () => {
      log.push("drift");
      return options.drift ?? false;
    },
    configureProduct: async () => ({ ok: true }),
    taskMutations: { inFlight: () => false },
    connectorStops,
    lostChat: createLostChat({
      conversation: cells.chat.readonlyConversation,
      directStart: cells.chat.directStart,
      readonlyTask: cells.chatTask.readonlyTask,
      attachmentTask: cells.chatTask.attachmentTask,
      configurationFailure: () => ({}) as never,
      snapshot: () => ({}) as never,
    }),
  };
  const signals = { ready: vi.fn(), dispose: vi.fn() };
  const start = () =>
    startDesktop(base as never, done as never, signals, () => true);

  const dialog = vi.fn();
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
      dialog: { showErrorBox: dialog, showMessageBox: vi.fn() },
      startupStage: (stage) => void log.push(`stage:${stage}`),
      traceStartupFailure: (code) =>
        cells.quit.trace.get()?.record({ stage: "startup-failed", code }),
      instance: done.instance as never,
      initialize: start,
      primaryStartup: {
        begin: (readiness) => void readiness.catch(() => {}),
      },
      publishInstallProof: () => void log.push("install-proof"),
      closeStartupSplash: () => {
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
    lostChat: done.lostChat,
    trace,
    core,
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
    start,
    run,
    receipt,
    marked,
    dialog,
    stderr,
  };
}

// Admission has no window and can take minutes after an update.
describe("a launch of the app while it is still being admitted", () => {
  it("shows that Farol is starting, only until admission ends", async () => {
    const ready = deferred();
    host.state.readying = ready.promise;
    const f = fixture({});
    const started = f.start();
    await idle();
    const [waiting] = host.state.activates;
    expect(host.state.activates).toHaveLength(1);
    expect(host.state.splashes).toBe(0);
    waiting?.();
    expect(host.state.splashes).toBe(1);
    ready.resolve();
    await started;
    expect(host.state.activates).not.toContain(waiting);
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
    expect(f.signals.ready).not.toHaveBeenCalled();
    expect(host.state.log).not.toContain("update-check");
    expect(host.state.log).not.toContain("drift");
  });

  // The ledger of one-shot operations hangs on the same two steps of the Quit
  // assembly as the live tasks: the claim and the save closer before the core.
  it("permits no Send after the claim and closes the core only behind a pending result", async () => {
    const window = deferred();
    const stored = deferred<never>();
    const ledger = ledgerBridge({ finish: () => stored.promise });
    const f = fixture({ window: window.promise, ledger });
    const started = f.start();
    await until(logged("window"));
    void f.operationLedger.finish("operation", {} as never);
    host.app.quit();
    expect(await f.operationLedger.permit("operation")).toMatchObject({
      status: "refused",
    });
    expect(ledger.intent).not.toHaveBeenCalled();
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
        await f.operationLedger.finish("operation", {} as never);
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
    expect(ledger.finish).toHaveBeenCalledOnce();
    expect(f.coreClose).toHaveBeenCalledOnce();
    expect(await f.receipt()).toMatchObject({ drained: true, unconfirmed: [] });
  });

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
      "model-endpoint",
      "window",
      "update-check",
      "install-proof",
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
    expect(
      host.state.log.filter((entry) => entry === "updater-close"),
    ).toHaveLength(1);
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
    const drift = deferred<boolean>();
    const f = fixture({ drift: drift.promise });
    const started = f.start();
    await until(logged("drift"));
    expect(f.signals.ready).toHaveBeenCalledOnce();
    host.state.menuQuit!();
    drift.resolve(true);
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
    expect(host.state.log).toContain("update-check");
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
        await writeRunMarker(root, {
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

// What the owner had stopped may still be saved as running by a run that did not
// end cleanly. The settings outlive the clean run after it, so that run ends it.
describe("a start after an unclean run", () => {
  const unclean = () =>
    writeRunMarker(root, {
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
    const ready = deferred();
    host.state.readying = ready.promise;
    const f = fixture({ drift: Promise.resolve(true) });
    const started = f.start();
    await idle();
    const [waiting] = host.state.activates;
    expect(waiting).toBeDefined();
    ready.resolve();
    await started;
    await until(logged("transport-watch"));
    // The end of admission ends the splash and says how that run ended.
    expect(host.state.activates).not.toContain(waiting);
    expect(host.state.log).toContain("connector-stop:renewed");
    expect(f.resumes).toMatchObject([
      { launch: { previousRunClean: false, settled: true } },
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

  it("hands it on where Quit comes before that Stop", async () => {
    await unclean();
    const window = deferred();
    const f = fixture({ window: window.promise });
    const started = f.start();
    await until(logged("window"));
    host.app.quit();
    window.resolve();
    await started;
    await quits(f, false);
    expect(host.state.log).not.toContain("connector-stop:renewed");
  });
});

describe("a core that is lost", () => {
  const settled = () =>
    host.state.log.filter((entry) => entry === "transport-watch").length === 2;

  it("is replaced through the owners of this run", async () => {
    host.state.connected = true;
    const ledger = ledgerBridge();
    const f = fixture({ ledger, drift: Promise.resolve(true) });
    await f.start();
    await until(logged("transport-watch"));
    const from = host.state.log.length;
    f.cells.chatTask.readonlyTask.set({} as never);
    f.cells.work.edit.set({} as never);
    f.cells.chat.directStart.set({} as never);
    f.cells.chat.readonlyConversation.set({ operationId: "sent" } as never);
    f.lose();
    expect(f.cells.run.engine.get()).toBe("restarting");
    await until(settled);
    expect(f.cells.run.engine.get()).toBe("restarted");
    expect(f.cells.run.engineRestarts.get()).toBe(1);
    expect(
      host.state.log.slice(from).filter((entry) => !entry.startsWith("stage:")),
    ).toEqual([
      "browser-withdrawn",
      "fence-forgotten",
      "controller-forgotten",
      "connector-reset",
      "core-discard",
      // Whatever the first start was, this one is a fresh one.
      "core-again:true",
      "settings-again",
      "staging-cleanup",
      "task-state",
      "context",
      "turns-replaced",
      "reconcile",
      // Not open yet where the first engine was lost during startup.
      "route-b",
      "drift",
      "transport-watch",
    ]);
    // Both journals, once for each engine.
    expect(ledger.recover).toHaveBeenCalledTimes(4);
    expect(f.cells.chatTask.readonlyTask.get()).toBeNull();
    expect(f.cells.work.edit.get()).toBeNull();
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
      launch: { settled: true, successor: true },
    });
  });

  it("is not succeeded in a connector that did not run", async () => {
    const f = fixture({ drift: Promise.resolve(true) });
    await f.start();
    await until(logged("transport-watch"));
    f.lose();
    await until(settled);
    expect(f.resumes[1]).toMatchObject({
      launch: { settled: true, previousRunClean: true },
    });
    expect(f.resumes[1]).not.toHaveProperty("launch.successor");
    expect(host.state.log).not.toContain("connector-stop:renewed");
  });

  // The next engine reads a connector that still runs from the settings, so it
  // is given a Stop of its own before it may give anything back.
  it.each([
    ["done", undefined, true],
    ["not done", "unknown", false],
  ] as const)(
    "is asked for the owner's lost Stop, which is %s",
    async (_, stops, answered) => {
      host.state.connected = true;
      const f = fixture({
        drift: Promise.resolve(true),
        ...(stops ? { stops } : {}),
      });
      await f.start();
      await until(logged("transport-watch"));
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
        launch: { settled: answered, previousRunClean: answered },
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
    // Those of startup, and none since.
    expect(ledger.recover).toHaveBeenCalledTimes(2);
    expect(f.cells.recovery.task.get()).toBe(kept);
    expect(host.state.log.filter((e) => e === "staging-cleanup")).toHaveLength(
      1,
    );
    expect(f.cells.run.engine.get()).toBe("restarting");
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
