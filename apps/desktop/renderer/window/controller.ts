// The window, composed: every owner is made here once and given what it may ask
// of the others. A method forwards to its owner; none decides anything.
import type { ProductTaskCommand } from "../../../../src/modules/chat/contract/product-task";
import { ProductTasksStateSchema } from "../../../../src/modules/chat/contract/product-task";
import { WindowStateSchema } from "../../../../src/pkg/ipc/shell";
import { TaskSurfaceStatusSchema } from "../../../../src/pkg/ipc/surface";
import type { EngineAction } from "../../../../src/pkg/ipc/runtime";
import type { NavigationShortcuts } from "../../../../src/pkg/ipc/shortcuts";
import type { ProductConfigurationCommand } from "../../../../src/pkg/product-settings/contract";
import { ConfigurationRequestOrder } from "../../../../src/ui/order";
import { ConnectionStatusClock } from "../../../../src/ui/renderer/connection/clock";
import type {
  Appearance,
  Destination,
  Intent,
  NativeRefreshResult,
  PreloadApi,
  RendererFacade,
  UpdateAction,
  WindowSnapshot,
} from "../../../../src/ui/renderer/contract";
import type { WorkspaceReadbackBinding } from "../../../../src/ui/workspace";
import { reads as archiveReads } from "../chat/archive/reads";
import { ConversationDraftStore } from "../chat/conversation/draft";
import { reads as historyReads } from "../chat/history/reads";
import { returnToSetup } from "../chat/session/back";
import { createSignIn, type SignIn } from "../chat/session/observation";
import { createRecord } from "../computer/activity/record";
import { watchLog } from "../computer/activity/watch";
import { deepTestUnconfirmedPatch } from "../computer/check/adopt";
import { withoutForeignRecovery } from "../computer/connection/recovery";
import {
  acknowledgeDelivery,
  observeDelivery,
} from "../computer/folder/deliver";
import { createEditRegistry } from "../computer/folder/edits";
import { askSelfTest } from "../computer/selftest/ask";
import { createBrowser, type Browser } from "../navigation/browser";
import { launchDestination, welcomeDestination } from "../navigation/history";
import { createHost, type Host } from "../navigation/host";
import { closedOverStoppedEngine, createLayout } from "../navigation/layout";
import { createVisits, movesLayout, type Visits } from "../navigation/visits";
import { createCompletion } from "../pages/setup/completion";
import { createUpdateView, type UpdateView } from "../release/update/adopt";
import { createUpdateIntents } from "../release/update/intents";
import { BootstrapProjectionSchema, initial } from "../snapshot";
import { sendTask } from "../task/work/send";
import { bootstrapPatch, startupStatus } from "./boot";
import { createConfigure } from "./configure";
import { createDispatch } from "./dispatch";
import { createKinds } from "./kinds";
import { createPreferences, type Preferences } from "./preferences";
import { createReadback, type Readback } from "./readback";
import { createSession } from "./session";
import { afterSettled } from "./settled";
import { createStore } from "./store";
import { createWrites, type Writes } from "./writes";

export class WindowController implements RendererFacade {
  readonly conversationDraft = new ConversationDraftStore();
  private readonly store = createStore(initial, {
    consequences: [
      (state, change) => this.visits.leaveGoneChat(state, change),
      withoutForeignRecovery,
      closedOverStoppedEngine,
      (state, change) => this.signin.endReads(state, change),
    ],
    published: (change) => {
      if (movesLayout(change)) this.layout.present();
    },
  });
  readonly getSnapshot = this.store.snapshot;
  readonly subscribe = this.store.subscribe;
  /** What every owner is given: the bridge, the snapshot and its one patch. */
  private readonly window;
  private readonly connection: ConnectionStatusClock;
  private readonly dispatcher = createDispatch({
    ...this.store,
    settled: (key, result) =>
      afterSettled(
        {
          refresh: () => this.refresh(),
          signin: this.signin,
          completeSetup: this.completeSetup,
        },
        key,
        result,
      ),
  });
  private readonly session = createSession({
    ...this.store,
    missed: () => {
      if (this.booting) this.overflow = true;
    },
    signin: {
      invalidate: () => this.signin.invalidate(),
      scheduleReads: () => this.signin.scheduleReads(),
    },
  });
  private readonly completeSetup = createCompletion({
    ...this.store,
    configure: (command, intention) => this.configure(command, intention),
  });
  // Window-local provenance and permanent consumption, never backend authority.
  private readonly edits = createEditRegistry(this.store);
  private readonly layout;
  private readonly signin: SignIn;
  private readonly readback: Readback;
  private readonly browser: Browser;
  private readonly visits: Visits;
  private readonly host: Host;
  private readonly updates;
  private readonly preferences: Preferences;
  private readonly writes: Writes;
  private readonly send: RendererFacade["configure"];
  private readonly updateView: UpdateView;
  private readonly record: (event: unknown) => void;
  private readonly order = new ConfigurationRequestOrder();
  private disposers: (() => void)[] = [];
  private startPromise: Promise<void> | null = null;
  private booting = true;
  private overflow = false;
  private refreshPending = false;
  // Only a session that found the bridge method present lets a send happen.
  readonly history = historyReads(
    this.session.reads(() => this.api.chatHistory),
    (request) => this.api.chatHistory!(request),
  );
  readonly archive = archiveReads(
    this.session.reads(() => this.api.retiredReplies),
    (request) => this.api.retiredReplies!(request),
  );
  constructor(
    private readonly api: PreloadApi,
    keepAppearance: (value: Appearance) => void = () => {},
    keepShortcuts: (value: NavigationShortcuts) => void = () => {},
    compact: () => boolean = () => false,
  ) {
    const order = this.order;
    // What each folder check was asked of, until a read has confirmed it.
    const checks = new Map<string, WorkspaceReadbackBinding>();
    const { snapshot, patch, disposed } = this.store;
    const window = (this.window = {
      ...{ api, snapshot, patch, disposed },
      booting: () => this.booting,
      configure: (command: ProductConfigurationCommand, intention: string) =>
        this.configure(command, intention),
      navigate: (destination: Partial<Destination>) =>
        this.navigate(destination),
      navigationRevision: () => this.visits.revision(),
    });
    this.connection = new ConnectionStatusClock({
      disposed,
      current: () => snapshot().connectionStatus,
      buildId: () => snapshot().buildId,
      environment: () => snapshot().environment,
      publish: (view) => patch({ connectionStatus: view }),
      readBootstrap: async () =>
        BootstrapProjectionSchema.safeParse(await api.bootstrap()).data ?? null,
    });
    const layout = (this.layout = createLayout({ ...window, compact }));
    const update = (this.updateView = createUpdateView({
      ...window,
      released: layout.presentHeld,
    }));
    this.updates = createUpdateIntents({
      ...window,
      dispatch: this.dispatcher.send,
      ...update,
    });
    const signin = (this.signin = createSignIn({
      ...window,
      timers: {
        set: (run, ms) => setTimeout(run, ms),
        clear: (handle) => clearTimeout(handle),
        now: () => performance.now(),
      },
      lifecycle: window,
      effects: {
        returnToSetup: () => this.returnToSetup(),
        completeSetup: this.completeSetup,
      },
    }));
    const readback = (this.readback = createReadback({
      ...window,
      counters: {
        order,
        browserRoute: () => this.browser.routeRevision(),
        stale: this.session.staleRevision,
      },
      effects: {
        ...this.session,
        reconcileSignIn: signin.reconcile,
        connection: {
          begin: () => this.connection.beginRead(),
          adopt: (data, read) => this.connection.adoptRead(data, read),
        },
        workspaceCommand: (intention) => checks.get(intention),
        consumeWorkspaceCommand: (intention) => {
          checks.delete(intention);
          this.dispatcher.release(intention);
        },
      },
    }));
    const tasksKnown = readback.tasksInitialized;
    const browser = (this.browser = createBrowser({
      ...window,
      send: this.dispatcher.send,
      signin,
    }));
    const visits = (this.visits = createVisits({
      ...window,
      ...{ tasksKnown, layout, browser, signin },
    }));
    const refresh = () => this.refresh();
    this.host = createHost({
      ...window,
      ...{ tasksKnown, visits, layout, signin, refresh },
      updatesOpened: () => this.updates.requestCheckOnOpen(window.booting()),
    });
    this.preferences = createPreferences({
      ...window,
      ...{ keepAppearance, keepShortcuts },
      send: this.dispatcher.send,
    });
    this.writes = createWrites({
      ...window,
      release: this.dispatcher.release,
      read: readback.refresh,
    });
    this.send = createConfigure({
      ...window,
      order,
      dispatch: this.dispatcher,
      adoptConfiguration: readback.adoptConfiguration,
      kinds: createKinds({
        ...window,
        ...{ signin, checks, edits: this.edits },
        presentBrowser: browser.present,
      }),
    });
    this.record = createRecord({
      ...window,
      buffer: readback.bufferEvent,
      missed: () => (this.overflow = true),
      stale: this.session.stale,
    });
  }
  /** Called exactly once by the window entrypoint, outside React. */
  start(): Promise<void> {
    if (this.startPromise) return this.startPromise;
    if (this.store.disposed()) return Promise.resolve();
    this.disposers = [
      this.api.onConfigurationChanged(() => {
        if (this.booting) this.refreshPending = true;
        else void this.refresh();
      }),
      this.api.onTasksState((value) => {
        const parsed = ProductTasksStateSchema.safeParse(value);
        if (!parsed.success) {
          this.session.stale();
          return;
        }
        if (this.booting) this.readback.bufferTasks(parsed.data);
        else this.readback.adoptTasks(parsed.data);
      }),
      this.api.onRuntimeEvent((value) => this.record(value)),
      this.api.onConnectionStatus?.((value) => this.connection.adopt(value)) ??
        (() => undefined),
      this.api.onInstalledUpdateState((value) => this.updateView.adopt(value)),
      this.api.onBrowserHistoryState?.((value) =>
        this.browser.adoptHistory(value),
      ) ?? (() => {}),
      this.api.onBrowserRouteState((value) => this.browser.adoptRoute(value)),
      this.api.onTaskSurfaceState((value) => {
        const parsed = TaskSurfaceStatusSchema.safeParse(value);
        if (parsed.success && parsed.data.state === "failed")
          this.session.stale();
      }),
      this.api.onPageNotice?.((value) => this.browser.adoptNotice(value)) ??
        (() => {}),
      // Host projections are mirrors, never owner navigation or overlay commands.
      this.api.onLayout(() => {}),
      this.api.onShellAction((value) => this.host.act(value)),
      this.api.onWindowState((value) => {
        const parsed = WindowStateSchema.safeParse(value);
        if (parsed.success) this.store.patch({ window: parsed.data });
      }),
    ];
    const browserRouteAtStart = this.browser.routeRevision();
    const browserHistoryAtStart = this.browser.historyRevision();
    const windowAtStart = this.getSnapshot().window;
    this.browser.readNotice();
    const order = this.order.begin();
    if (this.api.operations) {
      this.disposers.push(
        watchLog(this.api, this.store.disposed, this.store.patch),
      );
    }
    this.startPromise = (async () => {
      try {
        const connectionRead = this.connection.beginRead();
        const value = await this.api.bootstrap();
        if (this.store.disposed()) return;
        const parsed = BootstrapProjectionSchema.safeParse(value);
        if (!parsed.success) {
          this.store.patch({ status: "incompatible" });
          return;
        }
        const data = parsed.data;
        this.session.adoptHistoryContext(data.chatHistoryContext ?? null);
        if (data.connectionStatus !== undefined)
          this.connection.adoptRead(data, connectionRead);
        this.store.patch(
          bootstrapPatch({
            data,
            state: this.getSnapshot(),
            browserHistoryMoved:
              this.browser.historyRevision() !== browserHistoryAtStart,
            browserRouteMoved:
              this.browser.routeRevision() !== browserRouteAtStart,
            windowAtStart,
          }),
        );
        this.readback.adoptConfiguration(data.configuration, order);
        this.readback.adoptCredentialRecovery(data.credentialRecovery, order);
        // A contradictory revision stays stale instead of being cleared by
        // bootstrap completion or its automatic refresh.
        if (
          !this.readback.adoptTasks({
            revision: data.taskRevision,
            tasks: data.tasks,
          })
        )
          return;
        if (!this.readback.adoptBufferedTasks()) return;
        if (
          !this.visits.taskChosen() &&
          !this.host.waitingSectionSelects() &&
          this.getSnapshot().update.phase !== "applying" &&
          data.selectedTaskId !== "" &&
          this.getSnapshot().tasks.tasks.some(
            (task) => task.taskId === data.selectedTaskId,
          )
        ) {
          // Before any explicit task choice, blank history cursors are startup
          // placeholders. Restore them in place without adding navigation.
          this.visits.restoreTask(data.selectedTaskId);
        }
        const ids = new Set(
          this.getSnapshot().tasks.tasks.map(
            (task) => `${task.taskId}:${task.turnId}`,
          ),
        );
        this.store.patch({
          activity: this.api.operations
            ? this.getSnapshot().activity
            : this.readback.bufferedEvents(ids),
          status: startupStatus(this.getSnapshot(), this.overflow),
        });
        const { configuration } = this.getSnapshot();
        if (this.layout.revision() === 0 && configuration?.status === "ready") {
          const settings = configuration.settings;
          this.layout.startSidebar(settings.general.sidebarDefault);
          if (!this.host.sectionWaits()) {
            if (settings.setup.journey.dismissed)
              this.navigate(launchDestination(settings.general.openAtLaunch));
            // Incomplete setup always starts at Welcome. Replace the startup
            // placeholder so Back cannot reveal Home as a previous destination.
            else
              this.visits.replace(
                welcomeDestination(this.getSnapshot().destination),
              );
          }
        }
      } catch {
        this.store.patch({ status: "unavailable" });
      } finally {
        this.booting = false;
        this.readback.discardBuffered();
        this.host.settleSection();
      }
      if (this.store.disposed()) return;
      if (this.getSnapshot().route === "loaded") this.signin.observe();
      this.signin.scheduleReads();
      const revision = this.updateView.revision();
      try {
        const value = await this.api.installedUpdate({ kind: "status" });
        if (this.updateView.revision() === revision)
          this.updateView.adopt(value);
      } catch {
        if (this.updateView.revision() === revision) {
          this.updateView.unread();
        }
      }
      if (this.refreshPending || this.overflow) await this.refresh();
      await this.updates.settlePendingCheck(this.store.disposed());
    })();
    return this.startPromise;
  }
  /** Window teardown only. React observation disposers never call this. */
  dispose(): void {
    if (this.store.disposed()) return;
    this.store.dispose();
    this.connection.retire();
    this.signin.dispose();
    this.store.leave({ signInObservation: null });
    this.conversationDraft.dispose();
    this.host.forgetSection();
    for (const dispose of this.disposers) dispose();
    this.disposers = [];
    this.store.forgetListeners();
  }
  async refresh(): Promise<void> {
    await this.refreshReadback();
  }
  async engine(action: EngineAction): Promise<void> {
    // What came of it is what the next bootstrap says.
    await this.api.engine?.(action)?.catch(() => undefined);
  }
  answerPageNotice(action: "open" | "again" | "dismiss", id: number): void {
    this.browser.answerNotice(action, id);
  }
  refreshSignInStatus(): void {
    this.signin.observe();
  }
  refreshReadback(): Promise<NativeRefreshResult> {
    return this.writes.refresh();
  }
  lapseFolderCheck(intention: string): void {
    this.writes.lapse(intention);
  }
  reconcileWorkspaceReadback(
    receipt: NativeRefreshResult,
    intention: string,
    pending: WorkspaceReadbackBinding,
  ): Intent | null {
    return this.readback.reconcileWorkspace(receipt, intention, pending);
  }
  selfTest(command: unknown): Promise<unknown> {
    return askSelfTest(this.window, command);
  }
  configure(
    command: ProductConfigurationCommand,
    intention: string,
  ): Promise<Intent> {
    return this.send(command, intention);
  }
  markDeepTestUnconfirmed(operationId: string): void {
    const state = this.getSnapshot();
    this.store.patch(deepTestUnconfirmedPatch(state, operationId) ?? {});
  }
  task(command: ProductTaskCommand, intention: string): Promise<Intent> {
    const ports = {
      ...this.window,
      dispatch: this.dispatcher.send,
      adoptTasks: this.readback.adoptTasks,
      staleRevision: this.session.staleRevision,
    };
    return sendTask(ports, command, intention);
  }
  update(action: UpdateAction, noticeKey?: string): Promise<Intent> {
    return this.updates.update(action, noticeKey);
  }
  setAutomaticDownloads(enabled: boolean): Promise<Intent> {
    return this.updates.setAutomaticDownloads(enabled);
  }
  setInstallOnQuitPreference(enabled: boolean): Promise<Intent> {
    return this.updates.setInstallOnQuitPreference(enabled, this);
  }
  observeWorkspaceEdit(operationId: string): Promise<Intent> {
    return observeDelivery(this, operationId);
  }
  acknowledgeWorkspaceEdit(operationId: string): Promise<Intent> {
    return acknowledgeDelivery(this, operationId);
  }
  shortcuts(value: NavigationShortcuts): Promise<Intent> {
    return this.preferences.shortcuts(value);
  }
  appearance(value: Appearance): void {
    this.preferences.appearance(value);
  }
  navigate(destination: Partial<Destination>): void {
    this.visits.navigate(destination);
  }
  travel(direction: -1 | 1): void {
    this.visits.travel(direction);
  }
  toggleSidebar(_compact: boolean): void {
    this.layout.toggleSidebar();
  }
  overlay(kind: WindowSnapshot["overlay"]): void {
    this.layout.overlay(kind);
  }
  openUpdates(): void {
    this.host.openUpdates();
  }
  dismissOverlay(): void {
    this.layout.dismissOverlay();
  }
  returnToSetup(): void {
    returnToSetup({ ...this.window, signin: this.signin });
  }
  presentation(): void {
    this.layout.present();
  }
}
