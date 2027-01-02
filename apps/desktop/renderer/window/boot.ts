// The start of the window, in named steps: subscribe, read the bootstrap, adopt
// it, choose the first page, read again what was missed.
import type { z } from "zod";
import { ClaudeStateSchema } from "../../ipc/configuration/claude";
import { ProductTasksStateSchema } from "../../ipc/task/task";
import { engineDown } from "../../ipc/shell/runtime";
import { UpdateStateSchema, WindowStateSchema } from "../../ipc/shell/state";
import { TaskSurfaceStatusSchema } from "../../ipc/shell/surface";
import type { ConfigurationRequestOrder } from "./order";
import type {
  ConnectionStatusClock,
  ConnectionStatusRead,
} from "../computer/connection/clock";
import type { PreloadApi } from "../contract/preload";
import type { WindowSnapshot } from "../contract/snapshot";
import type { SignIn } from "../chat/session/observation";
import { watchLog } from "../computer/activity/watch";
import type { Change } from "../kit/change";
import type { Browser } from "../navigation/browser";
import { launchDestination, welcomeDestination } from "../navigation/history";
import type { Host } from "../navigation/host";
import type { Layout } from "../navigation/layout";
import type { Visits } from "../navigation/visits";
import { BootstrapProjectionSchema } from "./snapshot";
import type { Readback } from "./readback";
import type { Session } from "./session";

type Bootstrap = z.infer<typeof BootstrapProjectionSchema>;

/** Bootstrap fields adopted unless a newer event already moved them. */
export function bootstrapPatch(input: {
  data: Bootstrap;
  state: WindowSnapshot;
  browserHistoryMoved: boolean;
  browserRouteMoved: boolean;
  updateAtStart: WindowSnapshot["updateState"];
  windowAtStart: WindowSnapshot["window"];
}): Partial<WindowSnapshot> {
  const { data, state } = input;
  return {
    environment: data.environment,
    ...(!input.browserHistoryMoved && data.browserHistoryState
      ? { browserHistory: data.browserHistoryState }
      : {}),
    independentSession: data.independentSession === true,
    ...(!input.browserRouteMoved && data.browserRouteState
      ? { route: data.browserRouteState.state }
      : {}),
    buildId: data.build.buildId,
    installedVersion: {
      version: data.build.version,
      buildVersion: data.build.buildVersion ?? null,
      builtAt: data.build.builtAt,
      sourceCommit: data.build.sourceCommit,
      sourceDirty: data.build.sourceDirty,
    },
    runtime: data.runtimeState,
    connectionRuntime: data.connectionRuntime,
    ...(data.engine
      ? { engine: data.engine, engineRestarts: data.engineRestarts ?? 0 }
      : {}),
    updateState:
      state.updateState === input.updateAtStart
        ? data.updateState
        : state.updateState,
    window:
      state.window === input.windowAtStart ? data.windowState : state.window,
  };
}

/** Startup status once bootstrap has been adopted. */
export function startupStatus(
  state: WindowSnapshot,
  overflow: boolean,
): "stale" | "current" {
  return overflow ||
    state.configuration?.status !== "ready" ||
    state.runtime !== "ready" ||
    engineDown(state.engine)
    ? "stale"
    : "current";
}

export type BootPorts = Readonly<{
  api: PreloadApi;
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  disposed: () => boolean;
  /** The one order of the requests that bring settings back. */
  order: ConfigurationRequestOrder;
  connection: Pick<ConnectionStatusClock, "beginRead" | "adopt" | "adoptRead">;
  session: Pick<Session, "stale" | "adoptHistoryContext">;
  readback: Omit<Readback, "refresh">;
  signin: Pick<SignIn, "observe" | "scheduleReads">;
  layout: Pick<Layout, "revision" | "startSidebar">;
  browser: Pick<
    Browser,
    | "routeRevision"
    | "historyRevision"
    | "adoptRoute"
    | "adoptHistory"
    | "adoptNotice"
    | "readNotice"
  >;
  visits: Pick<Visits, "navigate" | "taskChosen" | "restoreTask" | "replace">;
  host: Pick<
    Host,
    "act" | "sectionWaits" | "waitingSectionSelects" | "settleSection"
  >;
  record: (event: unknown) => void;
  refresh: () => Promise<void>;
  completeSetup: () => void;
}>;

export type Boot = Readonly<{
  /** Starts the window; a second call gets the first start. */
  start: () => Promise<void>;
  /** Until the first read is adopted, or has failed. */
  booting: () => boolean;
  /** Something of the start was missed: it reads again at its end. */
  missed: () => void;
  /** Ends every subscription, in the order they began. */
  unsubscribe: () => void;
}>;

/** What the host had already told when the first read began. */
type Asked = Readonly<{
  route: number;
  history: number;
  update: WindowSnapshot["updateState"];
  window: WindowSnapshot["window"];
  order: number;
  connection: ConnectionStatusRead;
}>;

export function createBoot(ports: BootPorts): Boot {
  const { api, snapshot, patch, disposed } = ports;
  const { browser, readback, signin, visits } = ports;
  let started: Promise<void> | null = null;
  let booting = true;
  let missed = false;
  let refreshPending = false;
  let disposers: (() => void)[] = [];

  function subscribe(): void {
    disposers = [
      api.onConfigurationChanged(() => {
        if (booting) refreshPending = true;
        // The engine's own writes can be what the last step waited for.
        else void ports.refresh().then(ports.completeSetup);
      }),
      api.onTasksState((value) => {
        const parsed = ProductTasksStateSchema.safeParse(value);
        if (!parsed.success) ports.session.stale();
        else if (booting) readback.bufferTasks(parsed.data);
        else readback.adoptTasks(parsed.data);
      }),
      api.onRuntimeEvent(ports.record),
      api.onClaudeState?.((value) => {
        patch({
          claudeState: ClaudeStateSchema.safeParse(value).data ?? "unavailable",
        });
      }) ?? (() => {}),
      api.onConnectionStatus?.((value) => ports.connection.adopt(value)) ??
        (() => {}),
      api.onBrowserHistoryState?.(browser.adoptHistory) ?? (() => {}),
      api.onBrowserRouteState(browser.adoptRoute),
      api.onTaskSurfaceState((value) => {
        const parsed = TaskSurfaceStatusSchema.safeParse(value);
        if (parsed.success && parsed.data.state === "failed")
          ports.session.stale();
      }),
      api.onPageNotice?.(browser.adoptNotice) ?? (() => {}),
      // Host projections are mirrors, never owner navigation or overlay commands.
      api.onLayout(() => {}),
      api.onShellAction(ports.host.act),
      api.onUpdateState?.((value) => {
        const parsed = UpdateStateSchema.safeParse(value);
        if (parsed.success) patch({ updateState: parsed.data });
      }) ?? (() => {}),
      api.onWindowState((value) => {
        const parsed = WindowStateSchema.safeParse(value);
        if (parsed.success) patch({ window: parsed.data });
      }),
    ];
  }

  /** What the first read is compared with, taken before it is asked for. */
  function ask(): Asked {
    const asked = {
      route: browser.routeRevision(),
      history: browser.historyRevision(),
      update: snapshot().updateState,
      window: snapshot().window,
    };
    browser.readNotice();
    const order = ports.order.begin();
    if (api.operations) disposers.push(watchLog(api, disposed, patch));
    return { ...asked, order, connection: ports.connection.beginRead() };
  }

  /** Adopts the first read; false where the window cannot go on from it. */
  function adopt(value: unknown, asked: Asked): boolean {
    const parsed = BootstrapProjectionSchema.safeParse(value);
    if (!parsed.success) {
      patch({ status: "incompatible" });
      return false;
    }
    const data = parsed.data;
    ports.session.adoptHistoryContext(data.chatHistoryContext ?? null);
    if (data.connectionStatus !== undefined)
      ports.connection.adoptRead(data, asked.connection);
    patch(
      bootstrapPatch({
        data,
        state: snapshot(),
        browserHistoryMoved: browser.historyRevision() !== asked.history,
        browserRouteMoved: browser.routeRevision() !== asked.route,
        updateAtStart: asked.update,
        windowAtStart: asked.window,
      }),
    );
    readback.adoptConfiguration(data.configuration, asked.order);
    // A contradictory revision stays stale instead of being cleared by
    // bootstrap completion or its automatic refresh.
    if (
      !readback.adoptTasks({ revision: data.taskRevision, tasks: data.tasks })
    )
      return false;
    if (!readback.adoptBufferedTasks()) return false;
    restoreTask(data.selectedTaskId);
    const ids = new Set(
      snapshot().tasks.tasks.map((task) => `${task.taskId}:${task.turnId}`),
    );
    patch({
      activity: api.operations
        ? snapshot().activity
        : readback.bufferedEvents(ids),
      status: startupStatus(snapshot(), missed),
    });
    return true;
  }

  /**
   * Before any explicit task choice, blank history cursors are startup
   * placeholders. Restore them in place without adding navigation.
   */
  function restoreTask(selected: string): void {
    const { tasks } = snapshot();
    if (
      !visits.taskChosen() &&
      !ports.host.waitingSectionSelects() &&
      selected !== "" &&
      tasks.tasks.some((task) => task.taskId === selected)
    )
      visits.restoreTask(selected);
  }

  /** The page the window opens on, unless the owner has moved it already. */
  function chooseFirstPage(): void {
    const { configuration, destination } = snapshot();
    if (ports.layout.revision() !== 0 || configuration?.status !== "ready")
      return;
    const { general, setup } = configuration.settings;
    ports.layout.startSidebar(general.sidebarDefault);
    if (ports.host.sectionWaits()) return;
    if (setup.journey.dismissed)
      visits.navigate(launchDestination(general.openAtLaunch));
    // Incomplete setup always starts at Welcome. Replace the startup
    // placeholder so Back cannot reveal Home as a previous destination.
    else visits.replace(welcomeDestination(destination));
  }

  async function run(asked: Asked): Promise<void> {
    try {
      const value = await api.bootstrap();
      if (disposed()) return;
      // Without a first read to go on from, nothing more is asked.
      if (!adopt(value, asked)) return;
      chooseFirstPage();
    } catch {
      patch({ status: "unavailable" });
    } finally {
      booting = false;
      readback.discardBuffered();
      ports.host.settleSection();
    }
    if (disposed()) return;
    if (snapshot().route === "loaded") signin.observe();
    signin.scheduleReads();
    if (refreshPending || missed) await ports.refresh();
  }

  return {
    booting: () => booting,
    missed() {
      if (booting) missed = true;
    },
    start() {
      if (started) return started;
      if (disposed()) return Promise.resolve();
      subscribe();
      started = run(ask());
      return started;
    },
    unsubscribe() {
      for (const dispose of disposers) dispose();
      disposers = [];
    },
  };
}
