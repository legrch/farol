// The desktop's own composition without a window: its startup, commands, restart
// of a lost engine and Quit, over the built engine and a client that listens on
// loopback only. Not here are Electron, the page, Codex, live tasks, the local
// runtime and an installed update; no account or provider is reached.
import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import { setTimeout as delay } from "node:timers/promises";

import { composeAuthority } from "../../apps/desktop/boot/authority";
import { composeConfiguration } from "../../apps/desktop/boot/configuration";
import { composeServices } from "../../apps/desktop/boot/services";
import { startDesktop } from "../../apps/desktop/boot/startup";
import { SocketConnectorClient } from "../../apps/desktop/bridge/connector";
import { loadConnectorLaunch } from "../../apps/desktop/bridge/connector-launch";
import type { Json } from "../../apps/desktop/bridge/wire";
import { createLostChat } from "../../apps/desktop/chat/lost";
import { createWorkspaceCommands } from "../../apps/desktop/configuration/files";
import { createWorkspaceHost } from "../../apps/desktop/configuration/workspace";
import type { DesktopGoCore } from "../../apps/desktop/core/host";
import { createExecutableHost } from "../../apps/desktop/host/executable";
import { configurationFailures } from "../../apps/desktop/host/failure";
import { desktopStatePaths } from "../../apps/desktop/host/paths";
import { hostCells } from "../../apps/desktop/host/state";
import { ConnectorMember } from "../../apps/desktop/mcp/member";
import { writeRunMarker } from "../../src/apps/desktop/run-marker";
import type { BuildIdentity } from "../../src/pkg/build-info/identity";
import type {
  ProductConfigurationResult,
  ProductSettings,
} from "../../src/pkg/product-settings/contract";
import { fakeApp, running, type Running } from "./desk-electron";
import { createEngineLink } from "./engine-link";

export const build: BuildIdentity = {
  schema: 1,
  product: "Farol",
  version: "0.0.0",
  bundleId: "io.github.legrch.farol",
  updateChannel: "local-preview-only",
  builtAt: "2026-10-04T00:00:00.000Z",
  sourceCommit: "b".repeat(40),
  sourceTreeDigest: "c".repeat(64),
  sourceDirty: false,
  buildId: "a".repeat(64),
};
export const tunnelId = `tunnel_${"a".repeat(32)}`;
const until = { millis: 45_000, look: 10 };
/** A page that is slow asks for the receipt later than the check does. */
const pagePollMs = 1_000;

/** The engine of this tree with the declaration the desktop starts it by. */
export function buildDeskEngine(directory: string) {
  const executable = path.join(directory, "farol-backend");
  execFileSync(
    "go",
    [
      "build",
      "-ldflags",
      `-X github.com/legrch/farol/apps/engine/boot.BuildID=${build.buildId}`,
      "-o",
      executable,
      "./apps/engine/cmd/farol",
    ],
    { cwd: path.resolve(import.meta.dirname, "../..") },
  );
  const bytes = fs.readFileSync(executable);
  const declaration = {
    schema: "farol-core-artifact/1",
    build: {
      buildId: build.buildId,
      sourceSHA: build.sourceCommit,
      sourceTreeDigest: build.sourceTreeDigest,
      platform: {
        goos: process.platform,
        goarch: process.arch === "x64" ? "amd64" : process.arch,
      },
    },
    binary: {
      path: "farol-backend",
      size: bytes.length,
      sha256: createHash("sha256").update(bytes).digest("hex"),
    },
  };
  fs.writeFileSync(
    path.join(directory, "core-artifact.json"),
    JSON.stringify(declaration),
  );
  return { directory, declaration };
}
export type DeskEngine = ReturnType<typeof buildDeskEngine>;

// Before the client of the desktop's end-to-end tests does what it is asked, it
// notes that, and ends the engine where the test placed the kill.
const prelude = (home: string) => `#!${process.execPath}
{
  const fs = require("node:fs");
  const home = ${JSON.stringify(home)};
  const [, , command] = process.argv;
  fs.appendFileSync(home + "/client.log", JSON.stringify([process.pid, ...process.argv.slice(2)]) + "\\n");
  try {
    const at = JSON.parse(fs.readFileSync(home + "/kill.json", "utf8"));
    if (at.command === command) {
      fs.unlinkSync(home + "/kill.json");
      process.kill(at.pid, "SIGKILL");
    }
  } catch {}
}
`;

export async function waitFor(what: string, done: () => boolean) {
  const limit = performance.now() + until.millis;
  while (!done()) {
    if (performance.now() > limit) throw new Error(`never: ${what}`);
    await delay(until.look);
  }
}

const alive = (pid: number) => {
  try {
    process.kill(pid, 0);
    return true;
  } catch {
    return false;
  }
};

/** Whether that is this client, and not a later process with its number. */
const isClient = (client: string, pid: number) => {
  try {
    const shown = execFileSync(
      "ps",
      ["-ww", "-o", "command=", "-p", String(pid)],
      { encoding: "utf8" },
    );
    return shown.includes(client);
  } catch {
    return false;
  }
};

/** One Mac: a profile, a home and folders that outlive each run of the app. */
export function machine(engine: DeskEngine, parent: string) {
  const root = fs.mkdtempSync(path.join(parent, "k-"));
  const at = (name: string) => path.join(root, name);
  for (const name of ["data", "home", "t", "one", "two"])
    fs.mkdirSync(at(name), { mode: 0o700 });
  const home = at("home");
  const client = path.join(home, "tunnel-client.cjs");
  fs.writeFileSync(
    client,
    prelude(home) +
      fs.readFileSync(
        path.resolve(import.meta.dirname, "../e2e/tunnel-client.fixture.cjs"),
        "utf8",
      ),
    { mode: 0o700 },
  );
  const paths = desktopStatePaths({ userData: at("data"), tmpdir: at("t") });
  fs.mkdirSync(paths.state, { mode: 0o700 });
  const calls = () =>
    (fs.existsSync(path.join(home, "client.log"))
      ? fs.readFileSync(path.join(home, "client.log"), "utf8")
      : ""
    )
      .split("\n")
      .filter(Boolean)
      .map((line) => JSON.parse(line) as [number, ...string[]]);
  return {
    engine,
    paths,
    at,
    client,
    picks: at("one"),
    /** Every message the page was given to send. */
    sends: 0,
    runs: () => calls().filter(([, command]) => command === "run").length,
    /** The clients that run now. */
    clients: () =>
      calls()
        .filter(([pid, command]) => command === "run" && alive(pid))
        .map(([pid]) => pid),
    /** The client itself ends the engine as it is asked for this command. */
    killAt: (command: string, pid: number) =>
      fs.writeFileSync(
        path.join(home, "kill.json"),
        JSON.stringify({ command, pid }),
      ),
    /** The launch file the newest connector was given. */
    launchFile: () =>
      calls()
        .flatMap((call) => call.slice(1) as string[])
        .flatMap((text) => [
          ...text.matchAll(/'--launch-contract' '([^']+)'/gu),
        ])
        .at(-1)![1]!,
    remove: () => {
      for (const pid of calls().map(([one]) => one))
        if (alive(pid) && isClient(client, pid)) process.kill(pid, "SIGKILL");
      fs.rmSync(root, { recursive: true, force: true, maxRetries: 5 });
    },
  };
}
export type Machine = ReturnType<typeof machine>;

/** One run of the app on that Mac, once its startup is over. */
export async function launch(mac: Machine) {
  const link = createEngineLink();
  const fake = fakeApp({
    userData: mac.at("data"),
    home: mac.at("home"),
    temp: mac.at("t"),
  });
  const updates: Running["updates"] = { options: null, cores: [] };
  const scope = { app: fake.app, link, updates };
  const within = <T>(work: () => T): T => running.run(scope, work);
  const stages: string[] = [];
  const cells = hostCells("");
  const statePaths = () => mac.paths;
  const none = () => undefined;
  const nothing = async () => undefined;
  const no = () => false;
  let started = false;
  const { configurationFailure: failure } = configurationFailures(
    cells.desk.configuration.get,
  );
  const base = {
    cells,
    directory: mac.engine.directory,
    declarations: {
      compiledGoCore: mac.engine.declaration,
      compiledGoResources: null,
      compiledGoShell: null,
    },
    parts: {
      announceDrainedQuit: no,
      updateIdleCheckMs: 3_600_000,
      createDesktopHelperLifetime: () => ({}),
    },
    configurationFailure: failure,
    embeddedBrowserEnabled: () => started,
    chatGptTaskAdmissionReady: () => true,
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
    },
  } as never;
  // What the owner picks in a dialog, and the switch that names the client.
  const picked = {
    window: cells.view.window.get,
    showOpenDialog: async (
      _: unknown,
      options: Readonly<{ properties?: readonly string[] }>,
    ) => ({
      canceled: false,
      filePaths: [
        options.properties?.includes("openFile")
          ? path.join(mac.picks, "note.md")
          : mac.picks,
      ],
    }),
    env: { FAROL_E2E: "1", FAROL_E2E_TUNNEL_CLIENT: mac.client },
  };
  const operations = new Proxy(
    { begin: () => none, snapshot: async () => ({}) },
    { get: (own, name) => own[name as keyof typeof own] ?? none },
  );
  const done = {
    codexAgentOperationActive: no,
    operationsStore: () => operations,
    openedOperationsStore: none,
    liveTaskRoutes: new Map(),
    managedChatGptRoutes: new Set(),
    taskMutations: { inFlight: no, tryEnter: () => ({ release: none }) },
    taskOwner: { saved: async () => true },
    startupStage: (stage: string) => void stages.push(stage),
    instance: () => ({ listenForSecondInstance: none }),
    showStartupSplash: none,
    reportOwnedBackendLifecycle: none,
    reportQualificationObservation: none,
    codexHostProcessHomePath: async () => mac.at("home"),
    contextHost: {
      recovery: { get: () => ({ status: "reconciled", unresolved: 0 }) },
      routeB: { get: () => null, set: none },
      fenceRecorded: async () => false,
      leaveContextStore: none,
      initializeCodexContextController: nothing,
      reconcileContextAfterRestart: nothing,
      forgetController: none,
      replaceRouteTurns: none,
      initializeRouteBRuntime: nothing,
    },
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
    createManagedChatGptRoute: () => page(),
    readonlyAccountCommands: {},
    deepTestAcknowledgements: new Map(),
    deepTestRequests: new Map(),
  } as unknown as Parameters<typeof startDesktop>[1];
  const core = (): DesktopGoCore => cells.desk.goCore.get()!;
  const settings = (): ProductSettings => {
    const shown = cells.desk.configuration.get()!.snapshot();
    if (shown.status !== "ready") throw new Error(`settings ${shown.status}`);
    return shown.settings;
  };
  const connector = () => settings().connectors.secureMcp;

  // The page of ChatGPT: a message it is given reaches the app, which calls the
  // tool that the message asks for.
  function page() {
    const idle = async () => ({
      ok: true as const,
      release: nothing,
      recheck: async () => ({ ok: true as const }),
    });
    return {
      preload: nothing,
      dispose: none,
      composerHoldsContent: async () => false,
      openTemporaryChat: nothing,
      captureConnectionCheckDocument: () => null,
      acquireUpdateIdle: idle,
      acquireUpdateClose: idle,
      runReadonlyTask: async (
        _prompt: string,
        _files: unknown,
        observer: Readonly<{
          onDispatchIntent: () => Promise<void>;
          onSendAcknowledged: () => Promise<void>;
          readConnectorReceipt: () => Promise<boolean>;
        }>,
      ) => {
        await observer.onDispatchIntent();
        mac.sends += 1;
        await observer.onSendAcknowledged();
        void verify().catch(none);
        while (!(await observer.readConnectorReceipt()))
          await delay(pagePollMs);
        return { state: "receipt_confirmed", code: null };
      },
    };
  }

  async function verify() {
    const app = await member();
    await app.ask("computer.connector.verify", {
      challenge: connector().challenge!.value,
      workspaceId: settings().computer.workspaces[0]!.workspaceId,
      callId: randomUUID(),
    });
  }

  /** The connector's process, joined as its own entry joins. */
  async function member() {
    const { launch: given, sha256 } = loadConnectorLaunch(mac.launchFile());
    const stream = new SocketConnectorClient(given.opened.endpoint);
    await stream.connect();
    const joined = await ConnectorMember.join(stream, sha256);
    // It leaves when a Stop arrives.
    void joined.watch(
      () =>
        void joined
          .leave({ effectsUnresolved: false })
          .catch(none)
          .finally(() => stream.close()),
    );
    const ask = async (method: string, body: Json) => {
      const answer = await stream.request(method, body);
      if (answer.status !== "ok") throw new Error(answer.code);
      return answer;
    };
    const call = () => ({
      requestId: randomUUID(),
      context: stream.verifiedContext,
    });
    return {
      stream,
      ask,
      call,
      opened: given.opened,
    };
  }

  const resumes = () =>
    stages.filter((stage) => stage.startsWith("connector-resum")).length;
  await within(async () => {
    Object.assign(
      done,
      composeAuthority(base, {
        desktopAdmission: () => done.desktopAdmission,
        codexAgentOperationActive: no,
        fenceRecovery: () => done.contextHost.recovery.get(),
        installedUpdates: () => done.installedUpdates,
        e2eTunnelClientExecutable: () => mac.client,
      }),
    );
    Object.assign(
      done,
      composeServices(base, done, {
        applyLayout: none,
        stopsAnswered: () => done.connectorStops.answered(),
      }),
    );
    Object.assign(done, {
      ...createWorkspaceHost({
        ...picked,
        folderLink: () => cells.desk.goCore.get()?.documents ?? null,
        facts: done.desktopFacts,
      } as never),
      ...createWorkspaceCommands({
        ...picked,
        configuration: cells.desk.configuration.get,
        configurationFailure: failure,
        desktopGoCore: cells.desk.goCore.get,
        compiledGoCore: () => mac.engine.declaration,
      } as never),
      ...createExecutableHost({
        ...picked,
        configuration: cells.desk.configuration.get,
        configurationFailure: failure,
        authorityCommands: () => done.authorityCommands,
        statePaths,
        buildIdentity: build,
        directory: mac.engine.directory,
        probeTunnelClient: (input: never) =>
          cells.connector.runtime.get()!.probe(input),
      } as never),
      lostChat: createLostChat({
        conversation: cells.chat.readonlyConversation,
        directStart: cells.chat.directStart,
        readonlyTask: cells.chatTask.readonlyTask,
        configurationFailure: failure,
        snapshot: () => cells.desk.configuration.get()!.snapshot(),
      }),
    });
    Object.assign(done, composeConfiguration(base, done));
    await startDesktop(
      base,
      done,
      { ready: none, dispose: none } as never,
      () => true,
    );
    cells.view.window.set({
      isDestroyed: no,
      webContents: { send: none },
    } as never);
    started = true;
    await waitFor("the connector's launch", () => resumes() === 1);
  });

  // The next run asks whether the process of this one still runs, and that is
  // the test's own. A drained Quit has left no marker to change.
  async function leave() {
    if (fs.existsSync(path.join(mac.paths.state, "running.json")))
      await writeRunMarker(mac.paths.state, {
        pid: 2_147_000_000,
        now: 0,
        bootTime: null,
        processStart: null,
      });
  }

  return {
    link,
    cells,
    updates,
    core,
    settings,
    connector,
    member: () => within(member),
    stops: () => done.connectorStops,
    recovery: () => done.credentialRecovery(),
    /** One command of the window. */
    ask: (command: object): Promise<ProductConfigurationResult> =>
      within(() => done.configureProduct(command)),
    /**
     * What a command leaves behind its answer is over: the engine was told of the
     * facts and has answered every effect, or it was killed. Whether it holds
     * the facts as they are.
     */
    rests: async (): Promise<boolean> => {
      const told = await within(() => done.desktopFacts.changed());
      await waitFor(
        "the answers of the engine",
        () => link.killed() || link.open().length === 0,
      );
      return told;
    },
    within,
    /** The engine after so many restarts is there, and the connector settled. */
    restarted: (times: number) =>
      waitFor(
        `restart ${times}`,
        () =>
          cells.run.engine.get() === "stopped" ||
          (cells.run.engineRestarts.get() === times && resumes() > times),
      ),
    quit: async (): Promise<boolean> => {
      within(() => fake.app.quit());
      await fake.exited;
      await leave();
      const said = JSON.parse(
        fs.readFileSync(path.join(mac.paths.state, "last-quit.json"), "utf8"),
      ) as { drained: boolean };
      return said.drained;
    },
    /** The app is gone in one moment, and its engine with it. */
    crash: async () => {
      (
        done.desktopAdmission as unknown as Record<"quitting", boolean>
      ).quitting = true;
      const gone = link.pid();
      link.kill();
      await waitFor("the engine's end", () => !alive(gone));
      const { connectorTransportTimer, connectorStatusTimer } =
        done.connectorHost;
      clearInterval(connectorTransportTimer.current ?? undefined);
      clearInterval(connectorStatusTimer.current ?? undefined);
      await leave();
    },
  };
}
export type Desk = Awaited<ReturnType<typeof launch>>;
