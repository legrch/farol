import { bootstrapPatch, startupStatus } from "./boot";
import { createBrowser, type Browser } from "../navigation/browser";
import { launchDestination, welcomeDestination } from "../navigation/history";
import { createHost, type Host } from "../navigation/host";
import {
  closedOverStoppedEngine,
  createLayout,
  type Layout,
} from "../navigation/layout";
import { createVisits, movesLayout, type Visits } from "../navigation/visits";
import {
  answeredByRead,
  outcomeUnconfirmed,
  takesAway,
} from "../../../../src/ui/renderer/command-eligibility";
import { ConnectionStatusClock } from "../../../../src/ui/renderer/connection/clock";
import {
  parseNavigationShortcuts,
  type NavigationShortcuts,
} from "../../../../src/pkg/ipc/shortcuts";
import type { WorkspaceReadbackBinding } from "../../../../src/ui/workspace";
import { workspaceEditToAcknowledge } from "../../../../src/ui/delivery";
import { ConversationDraftStore } from "../chat/conversation/draft";
import { z } from "zod";
import { adoptReadConversation } from "../chat/conversation/state";
import { appendActivity, eventEntry } from "../computer/activity/events";
import { list as activityList } from "../computer/activity/list";
import {
  setupCompletionKey,
  setupCompletionProof,
} from "../../../../src/ui/renderer/completion";
import { displayCode } from "../kit/intent";
import { createStore } from "./store";
import { createDispatch } from "./dispatch";
import { createSession } from "./session";
import {
  recoveryRetryPatch,
  withoutForeignRecovery,
} from "../computer/connection/recovery";
import { reads as archiveReads } from "../chat/archive/reads";
import { reads as historyReads } from "../chat/history/reads";
import {
  deepTestUnconfirmedPatch,
  intentPatch,
  answeredFlowStopPatch,
  settledOriginalPatch,
} from "./latch";
import { pendingStarts } from "../computer/connection/cancel";
import {
  followsSelectedTask,
  rearmsSetupCompletion,
  shortcutsReply,
  taskFailure,
  taskReceiptUnknown,
} from "./outcome";
import {
  ProductTaskCommandSchema,
  ProductTaskCommandResultSchema,
  ProductTasksStateSchema,
} from "../../../../src/modules/chat/contract/product-task";
import { InstalledUpdateViewSchema } from "../../../../src/modules/release/contract/installed";
import { ClientEventSchema } from "../../../../src/modules/chat/contract/events";
import { WindowStateSchema } from "../../../../src/pkg/ipc/shell";
import { type EngineAction } from "../../../../src/pkg/ipc/runtime";
import { TaskSurfaceStatusSchema } from "../../../../src/pkg/ipc/surface";
import {
  ConfigurationRequestOrder,
  configurationEvidenceRevision,
} from "../../../../src/ui/order";
import { classifyConfigurationResponse } from "../../../../src/ui/outcome";
import type { ProductConfigurationCommand } from "../../../../src/pkg/product-settings/contract";

import type { ProductTaskCommand } from "../../../../src/modules/chat/contract/product-task";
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
import { BootstrapProjectionSchema, initial } from "../snapshot";
import {
  createUpdateIntents,
  type UpdateIntents,
} from "../release/update/intents";
import { createReadback, type Readback } from "./readback";
import { createSignIn, type SignIn } from "../signin";
import { createEditRegistry, settlesAcknowledgedEdit } from "../edits";
import {
  admitConfiguration,
  completesSetupKey,
  configurationIntent,
  connectorSetupRefusal,
  directChatPreviewReceipt,
  isConnectorVerifyKey,
  isReadConversationCommand,
  opensNativeSurface,
  outcomeUnknown,
  readAccountReceipt,
  readConversationAdoption,
  readPreviewReceipt,
  signInCheckToRetain,
  signInReturnTarget,
  startsSignInAttempt,
  unconfirmedReceipt,
  workspaceEditConsumedRefusal,
  workspaceEditPreviewOwner,
  workspaceEditPreviewUnconfirmed,
  workspaceReadbackFor,
} from "../configure";

export class WindowController implements RendererFacade {
  readonly conversationDraft = new ConversationDraftStore();
  private readonly connection = new ConnectionStatusClock({
    disposed: () => this.disposed,
    current: () => this.state.connectionStatus,
    buildId: () => this.state.buildId,
    environment: () => this.state.environment,
    publish: (view) => this.patch({ connectionStatus: view }),
    readBootstrap: async () => {
      const parsed = BootstrapProjectionSchema.safeParse(
        await this.api.bootstrap(),
      );
      return parsed.success ? parsed.data : null;
    },
  });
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
  private readonly patch = this.store.patch;
  private readonly dispatcher = createDispatch({
    ...this.store,
    settled: (key, result) => this.settled(key, result),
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
  private readonly layout: Layout;
  private readonly browser: Browser;
  private readonly visits: Visits;
  private readonly host: Host;
  private get state(): WindowSnapshot {
    return this.store.snapshot();
  }
  private get disposed(): boolean {
    return this.store.disposed();
  }
  private disposers: (() => void)[] = [];
  private startPromise: Promise<void> | null = null;
  private booting = true;
  private readonly configOrder = new ConfigurationRequestOrder();
  private updateRevision = 0;
  private readonly updates: UpdateIntents;
  private readonly signin: SignIn;
  private readonly readback: Readback;
  private overflow = false;
  private refreshPending = false;
  private eventOrdinal = 0;
  private readonly automaticSetupCompletions = new Set<string>();
  private readonly refusedAutomaticSetupProofs = new Map<string, string>();
  private readonly workspaceReadbackCommands = new Map<
    string,
    WorkspaceReadbackBinding
  >();
  // Window-local provenance and permanent consumption, never backend authority.
  private readonly edits = createEditRegistry({ snapshot: () => this.state });
  constructor(
    private readonly api: PreloadApi,
    private readonly persistAppearance: (value: Appearance) => void = () => {},
    private readonly persistShortcuts: (
      value: NavigationShortcuts,
    ) => void = () => {},
    private readonly compactViewport: () => boolean = () => false,
  ) {
    this.layout = createLayout({
      ...this.store,
      api: this.api,
      compact: this.compactViewport,
    });
    this.updates = createUpdateIntents({
      api: this.api,
      snapshot: () => this.state,
      dispatch: (key, payload, run) => this.dispatcher.send(key, payload, run),
      adopt: (value) => this.adoptUpdate(value),
      revision: () => this.updateRevision,
    });
    this.signin = createSignIn({
      api: this.api,
      snapshot: () => this.state,
      patch: (value) => this.patch(value),
      configure: (command, intention) => this.configure(command, intention),
      timers: {
        set: (run, ms) => setTimeout(run, ms),
        clear: (handle) => clearTimeout(handle),
        now: () => performance.now(),
      },
      navigationRevision: () => this.visits.revision(),
      lifecycle: { disposed: () => this.disposed, booting: () => this.booting },
      effects: {
        returnToSetup: () => this.returnToSetup(),
        completeSetup: () => this.completeConfirmedSetup(),
      },
    });
    this.readback = createReadback({
      api: this.api,
      snapshot: () => this.state,
      patch: (value) => this.patch(value),
      counters: {
        order: this.configOrder,
        browserRoute: () => this.browser.routeRevision(),
        stale: this.session.staleRevision,
      },
      disposed: () => this.disposed,
      effects: {
        ...this.session,
        reconcileSignIn: () => this.signin.reconcile(),
        connection: {
          begin: () => this.connection.beginRead(),
          adopt: (data, read) => this.connection.adoptRead(data, read),
        },
        workspaceCommand: (intention) =>
          this.workspaceReadbackCommands.get(intention),
        consumeWorkspaceCommand: (intention) => {
          this.workspaceReadbackCommands.delete(intention);
          this.dispatcher.release(intention);
        },
      },
    });
    this.browser = createBrowser({
      ...this.store,
      api: this.api,
      booting: () => this.booting,
      send: this.dispatcher.send,
      configure: (command, intention) => this.configure(command, intention),
      navigationRevision: () => this.visits.revision(),
      signin: this.signin,
    });
    this.visits = createVisits({
      ...this.store,
      tasksKnown: this.readback.tasksInitialized,
      layout: this.layout,
      browser: this.browser,
      signin: this.signin,
    });
    this.host = createHost({
      ...this.store,
      api: this.api,
      booting: () => this.booting,
      tasksKnown: this.readback.tasksInitialized,
      visits: this.visits,
      layout: this.layout,
      signin: this.signin,
      updatesOpened: () => this.updates.requestCheckOnOpen(this.booting),
      refresh: () => void this.refresh(),
    });
  }
  /** Called exactly once by the window entrypoint, outside React. */
  start(): Promise<void> {
    if (this.startPromise) return this.startPromise;
    if (this.disposed) return Promise.resolve();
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
      this.api.onInstalledUpdateState((value) => this.adoptUpdate(value)),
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
        if (parsed.success) this.patch({ window: parsed.data });
      }),
    ];
    const browserRouteAtStart = this.browser.routeRevision();
    const browserHistoryAtStart = this.browser.historyRevision();
    const windowAtStart = this.state.window;
    this.browser.readNotice();
    const order = this.configOrder.begin();
    if (this.api.operations) {
      const readOperations = activityList(
        this.api,
        () => this.disposed,
        (changed) => this.patch(changed),
      );
      void readOperations();
      // A window nobody can see needs no refresh; it reads again once shown.
      const seen = () => {
        if (document.visibilityState !== "hidden") void readOperations();
      };
      const timer = setInterval(seen, 1500);
      document.addEventListener("visibilitychange", seen);
      this.disposers.push(() => {
        clearInterval(timer);
        document.removeEventListener("visibilitychange", seen);
      });
    }
    this.startPromise = (async () => {
      try {
        const connectionRead = this.connection.beginRead();
        const value = await this.api.bootstrap();
        if (this.disposed) return;
        const parsed = BootstrapProjectionSchema.safeParse(value);
        if (!parsed.success) {
          this.patch({ status: "incompatible" });
          return;
        }
        const data = parsed.data;
        this.session.adoptHistoryContext(data.chatHistoryContext ?? null);
        if (data.connectionStatus !== undefined)
          this.connection.adoptRead(data, connectionRead);
        this.patch(
          bootstrapPatch({
            data,
            state: this.state,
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
          this.state.update.phase !== "applying" &&
          data.selectedTaskId !== "" &&
          this.state.tasks.tasks.some(
            (task) => task.taskId === data.selectedTaskId,
          )
        ) {
          // Before any explicit task choice, blank history cursors are startup
          // placeholders. Restore them in place without adding navigation.
          this.visits.restoreTask(data.selectedTaskId);
        }
        const ids = new Set(
          this.state.tasks.tasks.map((task) => `${task.taskId}:${task.turnId}`),
        );
        this.patch({
          activity: this.api.operations
            ? this.state.activity
            : this.readback.bufferedEvents(ids),
          status: startupStatus(this.state, this.overflow),
        });
        if (
          this.layout.revision() === 0 &&
          this.state.configuration?.status === "ready"
        ) {
          const settings = this.state.configuration.settings;
          this.layout.startSidebar(settings.general.sidebarDefault);
          if (!this.host.sectionWaits()) {
            if (settings.setup.journey.dismissed)
              this.navigate(launchDestination(settings.general.openAtLaunch));
            // Incomplete setup always starts at Welcome. Replace the startup
            // placeholder so Back cannot reveal Home as a previous destination.
            else
              this.visits.replace(welcomeDestination(this.state.destination));
          }
        }
      } catch {
        this.patch({ status: "unavailable" });
      } finally {
        this.booting = false;
        this.readback.discardBuffered();
        this.host.settleSection();
      }
      if (this.disposed) return;
      if (this.state.route === "loaded") this.signin.observe();
      this.signin.scheduleReads();
      const revision = this.updateRevision;
      try {
        const value = await this.api.installedUpdate({ kind: "status" });
        if (this.updateRevision === revision) this.adoptUpdate(value);
      } catch {
        if (this.updateRevision === revision) {
          // Failed readback is a newer negative observation, not a settlement
          // of an already applying update or permission for an older reply.
          this.updateRevision++;
          if (this.state.update.phase !== "applying")
            this.patch({
              update: {
                phase: "unavailable",
                code: "UPDATE_STATUS_UNAVAILABLE",
              },
            });
        }
      }
      if (this.refreshPending || this.overflow) await this.refresh();
      await this.updates.settlePendingCheck(this.disposed);
    })();
    return this.startPromise;
  }
  /** Window teardown only. React observation disposers never call this. */
  dispose(): void {
    if (this.disposed) return;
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
  private record(value: unknown): void {
    if (this.api.operations) return;
    const parsed = ClientEventSchema.safeParse(value);
    if (!parsed.success) {
      this.session.stale();
      return;
    }
    const event = parsed.data;
    if (event.kind === "text.delta") return; // Transcript bodies never enter UI history.
    const task = this.state.tasks.tasks.find(
      (item) => item.taskId === event.taskId && item.turnId === event.turnId,
    );
    if (!this.booting && !task) return;
    const entry = eventEntry(event, task?.label, ++this.eventOrdinal);
    if (this.booting) {
      if (!this.readback.bufferEvent(entry)) this.overflow = true;
    } else this.patch({ activity: appendActivity(this.state.activity, entry) });
  }
  private adoptUpdate(value: unknown): void {
    // A newer invalid observation also fences older replies; it cannot revive
    // their status or release an already applying update.
    this.updateRevision++;
    const parsed = InstalledUpdateViewSchema.safeParse(value);
    if (parsed.success) {
      if (parsed.data.phase === "failed" || parsed.data.phase === "unavailable")
        parsed.data.code = displayCode(parsed.data.code);
      this.patch({ update: parsed.data });
      if (parsed.data.phase !== "applying") this.layout.presentHeld();
    } else if (this.state.update.phase !== "applying")
      this.patch({
        update: { phase: "unavailable", code: "UPDATE_STATE_INVALID" },
      });
    // An invalid projection cannot release the last known applying admission.
    // Keep deferred presentation until a valid settlement arrives.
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
    if (
      !this.signin.observationEntry() ||
      this.state.signInObservation?.pending
    )
      return;
    this.signin.observe();
  }
  async refreshReadback(): Promise<NativeRefreshResult> {
    // Taken before the read: only a write that had ended by then is answered.
    const writes = Object.values(this.state.intents).filter(answeredByRead);
    // A read may predate a write that is still under way: only a settled one
    // answers it.
    const receipt = await this.readback.refresh(writes.length > 0);
    if (
      receipt.status === "adopted" &&
      receipt.settled &&
      this.state.configuration?.status === "ready"
    )
      for (const write of writes) this.answerWrite(write);
    return receipt;
  }
  // A folder check past its bound, which no read can confirm: the saved
  // settings were read after it.
  lapseFolderCheck(intention: string): void {
    const write = this.state.intents[intention];
    if (outcomeUnconfirmed(write)) this.answerWrite(write);
  }
  // The saved settings were read, so an unconfirmed write of what they show
  // holds nothing more. Nothing is sent again, and its own outcome stays as
  // recorded.
  private answerWrite(write: Intent | undefined): void {
    if (!write || this.state.intents[write.id] !== write) return;
    this.dispatcher.release(write.id);
    this.patch(
      intentPatch(this.state, write.id, { ...write, savedValueRead: true }),
    );
  }
  reconcileWorkspaceReadback(
    receipt: NativeRefreshResult,
    intention: string,
    pending: WorkspaceReadbackBinding,
  ): Intent | null {
    return this.readback.reconcileWorkspace(receipt, intention, pending);
  }
  async selfTest(command: unknown): Promise<unknown> {
    if (this.disposed || !this.api.selfTest)
      return { ok: false, code: "SELF_TEST_UNAVAILABLE" };
    return this.api.selfTest(command);
  }
  // Only a session that found the bridge method present lets a send happen.
  readonly history = historyReads(
    this.session.reads(() => this.api.chatHistory),
    (request) => this.api.chatHistory!(request),
  );
  readonly archive = archiveReads(
    this.session.reads(() => this.api.retiredReplies),
    (request) => this.api.retiredReplies!(request),
  );
  private settled(key: string, result: Intent): void {
    // A concurrent bootstrap read can supersede the verification response
    // while still containing its earlier settings. Read the authoritative
    // state once more after confirmed completion; never repeat the test.
    if (result.state === "applied" && isConnectorVerifyKey(key))
      void this.refresh();
    this.signin.afterCommand(key, result);
    this.signin.confirm();
    this.signin.returnAfterConfirmed();
    if (result.state === "applied" && completesSetupKey(key))
      this.completeConfirmedSetup();
  }
  configure(
    value: ProductConfigurationCommand,
    intention: string,
  ): Promise<Intent> {
    // Capture validated values before digest/transport awaits. Caller mutation
    // must not change the original operation or its receipt correlation.
    const admission = admitConfiguration(value, intention);
    if (admission.route === "refuse") return Promise.resolve(admission.intent);
    if (admission.route === "present-browser") return this.browser.present();
    const command = admission.command;
    const requestedDestination = this.state.destination;
    if (startsSignInAttempt(command, requestedDestination)) {
      this.signin.startAttempt();
    }
    const signInCheck =
      command.kind === "chatgpt.verify" ? this.state.signInObservation : null;
    if (command.kind === "chatgpt.verify") {
      this.patch({ setupSignInCheck: null });
      this.signin.invalidate();
    }
    const overtaken =
      command.kind === "connector.stop" ? pendingStarts(this.state) : [];
    // Taking access away is sent again over a lost answer: the latch that
    // holds what gives access does not hold it.
    const earlier = this.state.intents[intention];
    const overUnknown = takesAway(command) && earlier?.state === "unknown";
    if (overUnknown) this.dispatcher.release(intention);
    const sent = this.dispatcher.send(
      intention,
      command,
      async () => {
        // Remember which fence a retry named, by its own receipt id, so that
        // only that retry can later outgrow the attempt it recovered. This runs
        // only once the command passed the duplicate check and is dispatched,
        // and never replaces an identity already recorded for the intention.
        const recorded = recoveryRetryPatch(this.state, command, intention);
        if (recorded) this.patch(recorded);
        const before = this.state;
        const unbound = connectorSetupRefusal(
          command,
          before.buildId,
          intention,
        );
        if (unbound) return unbound;
        if (command.kind === "computer.apply-workspace-edit") {
          if (
            this.edits.submit(command.operationId, intention, before) ===
            "consumed"
          )
            return workspaceEditConsumedRefusal(intention);
        }
        if (command.kind === "computer.observe-workspace-edit")
          this.edits.forgetObserved(command.operationId);
        const acknowledged =
          command.kind === "computer.ack-workspace-edit"
            ? this.edits.observed(command.operationId)
            : undefined;
        const readback = workspaceReadbackFor(command, before);
        if (readback) this.workspaceReadbackCommands.set(intention, readback);
        if (opensNativeSurface(command)) {
          const returnTarget = signInReturnTarget(
            command,
            requestedDestination,
          );
          if (returnTarget)
            this.patch({
              setupSignInReturn: this.state.setupSignInReturn ?? returnTarget,
            });
          // Commit renderer navigation before transport can reveal a native
          // surface. Host observations and late replies never own navigation.
          if (this.state.destination === requestedDestination) {
            const revision = this.visits.revision();
            this.navigate({ area: "chatgpt", taskId: "" });
            if (
              startsSignInAttempt(command, requestedDestination) &&
              this.visits.revision() === revision + 1 &&
              this.state.destination.area === "chatgpt" &&
              this.state.destination.taskId === "" &&
              this.state.setupSignInReturn
            ) {
              this.signin.recordReturnAttempt(
                this.state.setupSignInReturn,
                intention,
              );
            }
          }
        }
        const order = this.configOrder.begin();
        let transport: Parameters<typeof classifyConfigurationResponse>[0];
        try {
          transport = {
            settled: "fulfilled",
            value: await this.api.configure(command),
          };
        } catch {
          transport = { settled: "rejected" };
        }
        const outcome = classifyConfigurationResponse(transport);
        if (outcome.kind === "unconfirmed") return outcomeUnknown(intention);
        const unconfirmed = unconfirmedReceipt(
          command,
          outcome.result,
          intention,
          before,
          this.state,
        );
        if (unconfirmed) return unconfirmed;
        this.readback.adoptConfiguration(outcome.result.snapshot, order);
        const delivery = workspaceEditToAcknowledge(command, outcome);
        if (delivery && this.configOrder.isLatest(order))
          this.patch({ workspaceEditDelivery: delivery });
        if (
          command.kind === "computer.ack-workspace-edit" &&
          outcome.kind === "applied" &&
          before.workspaceEditDelivery === command.operationId
        )
          this.patch({
            deliveredEdits: [
              ...(this.state.deliveredEdits ?? []),
              command.operationId,
            ],
          });
        const revision = this.state.configuration
          ? configurationEvidenceRevision(
              this.state.configuration,
              outcome.result.snapshot,
              this.configOrder.isLatest(order),
            )
          : null;
        if (outcome.result.ok && outcome.result.evidence && revision !== null)
          this.patch({
            evidence: { revision, value: outcome.result.evidence },
          });
        if (outcome.result.ok) {
          const value = outcome.result.evidence;
          const retained = this.state.readPreview;
          if (isReadConversationCommand(command)) {
            // An independent refresh may win configuration snapshot ordering.
            // Conversation correlation still uses the exact current revision,
            // build and retained owner; do not adopt the older snapshot.
            const conversationRevision = this.state.configuration
              ? configurationEvidenceRevision(
                  this.state.configuration,
                  outcome.result.snapshot,
                  true,
                )
              : null;
            const adoption = readConversationAdoption(
              command,
              value,
              before,
              this.state,
              conversationRevision,
            );
            const next = adoption
              ? adoptReadConversation(
                  before.readConversation,
                  adoption.view,
                  adoption.input,
                )
              : null;
            if (!next)
              return {
                id: intention,
                state: "unknown",
                code: "READ_CONVERSATION_UNCONFIRMED",
              };
            this.patch({ readConversation: next });
          }
          if (command.kind === "chatgpt.inspect-chat-account") {
            const decision = directChatPreviewReceipt(
              command,
              intention,
              value,
              before,
              this.state,
              revision,
            );
            if (decision.kind === "unconfirmed") return decision.intent;
            this.patch({ directChatPreview: decision.receipt });
          } else if (command.kind === "chatgpt.cancel-readonly-task") {
            // Exact known cancellation retires this receipt even if a refresh won
            // snapshot ordering. A different operation is never removed.
            if (retained?.value.operationId === command.operationId)
              this.patch({ readPreview: null });
          } else if (command.kind === "chatgpt.prepare-readonly-task") {
            const decision = readPreviewReceipt(
              command,
              intention,
              value,
              retained,
              before,
              this.state,
              revision,
            );
            if (decision.kind === "unconfirmed") return decision.intent;
            this.patch({ readPreview: decision.receipt });
          } else if (
            command.kind === "chatgpt.inspect-readonly-account" ||
            command.kind === "chatgpt.approve-readonly-account"
          ) {
            const decision = readAccountReceipt(
              command,
              intention,
              value,
              retained,
              before,
              this.state,
              revision,
            );
            if (decision.kind === "unconfirmed") return decision.intent;
            this.patch({ readPreview: decision.receipt });
          }
        }
        const result = configurationIntent(intention, command, outcome);
        const retainedCheck = signInCheckToRetain(
          command,
          result,
          signInCheck,
          this.state.buildId,
        );
        if (retainedCheck) this.patch({ setupSignInCheck: retainedCheck });
        if (command.kind === "chatgpt.verify") this.signin.observe();
        const value = outcome.result.ok ? outcome.result.evidence : undefined;
        const previewing = workspaceEditPreviewOwner(
          command,
          value,
          before,
          this.state,
          revision,
          this.configOrder.isLatest(order),
        );
        if (
          previewing &&
          this.edits.retainPreview(previewing.preview, previewing.owner) ===
            "unconfirmed"
        )
          return workspaceEditPreviewUnconfirmed(intention);
        if (command.kind === "computer.observe-workspace-edit")
          // Only this parsed command reply can supply settlement evidence. Ambient
          // snapshots, delivery IDs and another intention's evidence cannot.
          this.edits.observe(command.operationId, {
            before,
            delivery,
            settled: revision !== null && this.configOrder.isLatest(order),
            result,
            value,
          });
        if (
          command.kind === "computer.ack-workspace-edit" &&
          result.state === "applied" &&
          revision !== null &&
          this.configOrder.isLatest(order) &&
          settlesAcknowledgedEdit(
            acknowledged,
            command.operationId,
            before,
            this.state,
          )
        ) {
          const settled = settledOriginalPatch(this.state, acknowledged);
          if (settled) this.patch(settled);
          // Retain both the submitted identity and the original dispatch latch.
          // Settlement permits a NEW operation, never another original Apply.
          this.edits.forgetObserved(command.operationId);
        }
        return result;
      },
      {
        operationId:
          command.kind === "connector.save-and-connect"
            ? command.operationId
            : undefined,
      },
    );
    this.dispatcher.stopOver(overtaken, sent);
    if (command.kind === "connector.stop" && !command.resume)
      void sent.then((result) => {
        const answered =
          result.state === "applied" ? answeredFlowStopPatch(this.state) : null;
        if (answered) this.patch(answered);
      });
    if (!overUnknown) return sent;
    // A refusal is shown as it is and says nothing of the answer that was lost.
    return sent.then((result) => {
      if (result.state === "refused")
        this.patch(intentPatch(this.state, intention, earlier));
      return result;
    });
  }
  markDeepTestUnconfirmed(operationId: string): void {
    if (this.disposed) return;
    const unconfirmed = deepTestUnconfirmedPatch(this.state, operationId);
    if (unconfirmed) this.patch(unconfirmed);
  }
  task(value: ProductTaskCommand, intention: string): Promise<Intent> {
    const parsed = ProductTaskCommandSchema.safeParse(value);
    if (!parsed.success)
      return Promise.resolve({
        id: intention,
        state: "refused",
        code: "TASK_COMMAND_INVALID",
      });
    // Bind validation, fingerprint and transport to the same owned values.
    const command = parsed.data;
    const nav = this.visits.revision();
    return this.dispatcher.send(intention, command, async () => {
      const build = this.state.buildId;
      const staleRevision = this.session.staleRevision();
      const result = ProductTaskCommandResultSchema.safeParse(
        await this.api.task(command),
      );
      if (!result.success) return taskReceiptUnknown(intention);
      const sameContext = () =>
        !this.disposed &&
        build === this.state.buildId &&
        staleRevision === this.session.staleRevision();
      // The operation receipt can settle without replacing a newer owner view.
      if (sameContext()) this.readback.adoptTasks(result.data.state);
      if (!result.data.ok) return taskFailure(result.data.error, intention);
      const selectedTaskId = result.data.selectedTaskId;
      const selected = result.data.state.tasks.find(
        (task) => task.taskId === selectedTaskId,
      );
      if (
        selected &&
        followsSelectedTask({
          sameContext: sameContext(),
          state: this.state,
          selected,
          navigationUnchanged: nav === this.visits.revision(),
        })
      )
        this.navigate({ area: "chatgpt", taskId: selected.taskId });
      return { id: intention, state: "applied", code: null };
    });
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
    return this.configure(
      { kind: "computer.observe-workspace-edit", operationId },
      `observe:${operationId}`,
    );
  }
  acknowledgeWorkspaceEdit(operationId: string): Promise<Intent> {
    if (operationId !== this.state.workspaceEditDelivery)
      return Promise.resolve({
        id: `ack:${operationId}`,
        state: "refused",
        code: "EXACT_DELIVERED_EDIT_REQUIRED",
      });
    return this.configure(
      { kind: "computer.ack-workspace-edit", operationId },
      `ack:${operationId}`,
    );
  }
  shortcuts(value: NavigationShortcuts): Promise<Intent> {
    const parsed = parseNavigationShortcuts(value);
    if (!parsed)
      return Promise.resolve({
        id: "shortcuts",
        state: "refused",
        code: "SHORTCUTS_INVALID",
      });
    return this.dispatcher.send("shortcuts", parsed, async () => {
      const reply = z
        .strictObject({ ok: z.boolean() })
        .safeParse(await this.api.setNavigationShortcuts(parsed));
      const result = shortcutsReply(reply);
      if (result.state !== "applied") return result;
      this.patch({ shortcuts: parsed });
      if (!this.disposed) this.persistShortcuts(parsed);
      return result;
    });
  }
  navigate(destination: Partial<Destination>): void {
    this.visits.navigate(destination);
  }
  travel(direction: -1 | 1): void {
    this.visits.travel(direction);
  }
  private completeConfirmedSetup(): void {
    const state = this.state;
    const key = setupCompletionKey(state, this.disposed);
    if (key === null) return;
    if (this.automaticSetupCompletions.has(key)) return;
    const proof = setupCompletionProof(state);
    if (proof === null) return;
    if (this.refusedAutomaticSetupProofs.get(key) === proof) return;
    // One completion write after confirmed checks. An uncertain result keeps
    // its original intent; rendering, polling and navigation never repeat it.
    this.automaticSetupCompletions.add(key);
    void this.configure(
      { kind: "setup.progress", currentStep: "connect", dismissed: true },
      "settings:setup.progress:",
    ).then((result) => {
      // These refusals precede transport or the host's Settings publication.
      // A fresh document observation may rearm them, never the same poll.
      // Unknown replies and potentially published writes keep the old latch.
      if (!rearmsSetupCompletion(result)) return;
      this.refusedAutomaticSetupProofs.set(key, proof);
      this.automaticSetupCompletions.delete(key);
      this.completeConfirmedSetup();
    });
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
  appearance(value: Appearance): void {
    if (this.disposed) return;
    this.patch({ appearance: value });
    this.persistAppearance(value);
  }
  returnToSetup(): void {
    const destination = this.state.setupSignInReturn;
    if (!destination || this.disposed || this.state.update.phase === "applying")
      return;
    this.signin.clearReturnAttempt();
    // Navigation remains available even when command evidence is stale or an
    // earlier effect is unknown. Explicit return consumes any continuation.
    this.patch({ setupSignInReturn: null });
    this.navigate(destination);
    void this.configure(
      { kind: "chatgpt.sign-in-return" },
      "settings:chatgpt.sign-in-return:",
    );
  }
  presentation(): void {
    this.layout.present();
  }
}
