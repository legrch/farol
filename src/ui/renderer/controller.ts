import {
  browserPresentationAllowed,
  credentialRecoveryMatches,
  fencesNothing,
  answeredByRead,
  outcomeUnconfirmed,
  supportExportAdmitted,
  takesAway,
} from "./command-eligibility";
import { OperationsSnapshotSchema } from "../../../apps/desktop/renderer/operations-contract";
import { ConnectionStatusClock } from "./connection/clock";
import {
  parseNavigationShortcuts,
  type NavigationShortcuts,
} from "../../pkg/ipc/shortcuts";
import type { WorkspaceReadbackBinding } from "../workspace";
import { workspaceEditToAcknowledge } from "../delivery";
import { AgentDraftStore } from "../draft";
import { ConversationDraftStore } from "./conversation-draft";
import { z } from "zod";
import {
  RetiredReplyQuerySchema,
  RetiredReplyResponseSchema,
} from "../../../apps/desktop/renderer/replies";
import {
  ChatHistoryQuerySchema,
  ChatHistoryReplySchema,
  type ChatHistoryQuery,
  type ChatHistoryReply,
  type ChatHistoryContext,
} from "../../pkg/ipc/history";
import { adoptReadConversation } from "./read-conversation-state";
import {
  appendActivity,
  eventEntry,
  operationsPatch,
  operationsReadFailure,
} from "./activity";
import { setupCompletionKey, setupCompletionProof } from "./completion";
import {
  chatHistoryCrossed,
  readSuperseded,
  readUnavailable,
  retiredReplyCrossed,
  sameOrBothAbsent,
} from "./fence";
import { immutable } from "./freeze";
import {
  deepTestUnconfirmedPatch,
  fingerprint,
  intentPatch,
  ordersSetupCheck,
  pendingPatch,
  recoveryRetryPatch,
  releasesLatch,
  keepsUnconfirmedCancel,
  settledOriginalPatch,
} from "./latch";
import { overtakenStart, pendingStarts } from "./cancel";
import {
  commandOutcomeUnknown,
  displayable,
  displayCode,
  followsSelectedTask,
  presentBrowserEarly,
  presentBrowserReply,
  rearmsSetupCompletion,
  shortcutsReply,
  taskFailure,
  taskReceiptUnknown,
} from "./outcome";
import {
  bootstrapPatch,
  browserPresentationDue,
  closedOverlayPatch,
  launchDestination,
  layoutArguments,
  navigatePatch,
  selectionAfter,
  startupStatus,
  travelPatch,
  welcomeDestination,
  withoutGoneTask,
} from "./projection";
import {
  validNavigation,
  sheets,
} from "../../../apps/desktop/renderer/navigation-destinations";
import { ProductConfigurationResultSchema } from "../../pkg/product-settings/contract";
import {
  ProductTaskCommandSchema,
  ProductTaskCommandResultSchema,
  ProductTasksStateSchema,
} from "../../modules/chat/contract/product-task";
import { InstalledUpdateViewSchema } from "../../modules/release/contract/installed";
import { ClientEventSchema } from "../../modules/chat/contract/events";
import {
  ShellActionSchema,
  ShellLayoutSchema,
  WindowStateSchema,
} from "../../pkg/ipc/shell";
import {
  BrowserRouteStatusSchema,
  BrowserHistoryStateSchema,
  BrowserHistoryReplySchema,
  type EngineAction,
  PageNoticeSchema,
} from "../../pkg/ipc/runtime";
import { TaskSurfaceStatusSchema } from "../../pkg/ipc/surface";
import {
  ConfigurationRequestOrder,
  configurationEvidenceRevision,
} from "../order";
import { classifyConfigurationResponse } from "../outcome";
import type { ProductConfigurationCommand } from "../../pkg/product-settings/contract";

import type { ProductTaskCommand } from "../../modules/chat/contract/product-task";
import type {
  Appearance,
  Destination,
  Intent,
  NativeRefreshResult,
  PreloadApi,
  RendererFacade,
  UpdateAction,
  WindowSnapshot,
} from "./contract";
import {
  BootstrapProjectionSchema,
  canSetInstallOnQuitPreference,
  initial,
} from "../../../apps/desktop/renderer/snapshot";
import {
  createUpdateIntents,
  type UpdateIntents,
} from "../../../apps/desktop/renderer/updates/intents";
import {
  createReadback,
  type Readback,
} from "../../../apps/desktop/renderer/readback";
import {
  createSignIn,
  type SignIn,
} from "../../../apps/desktop/renderer/signin";
import {
  createEditRegistry,
  settlesAcknowledgedEdit,
} from "../../../apps/desktop/renderer/edits";
import {
  admissionRefusal,
  admitConfiguration,
  bindingUnavailable,
  completesSetupKey,
  configurationIntent,
  connectorSetupRefusal,
  directChatPreviewReceipt,
  isConnectorVerifyKey,
  isReadConversationCommand,
  opensNativeSurface,
  outcomeUnknown,
  payloadConflict,
  readAccountReceipt,
  readConversationAdoption,
  readPreviewReceipt,
  signInCheckToRetain,
  signInReturnTarget,
  staleAdmissionRefusal,
  startsSignInAttempt,
  unconfirmedReceipt,
  workspaceEditConsumedRefusal,
  workspaceEditPreviewOwner,
  workspaceEditPreviewUnconfirmed,
  workspaceReadbackFor,
} from "../../../apps/desktop/renderer/configure";
import {
  currentDestination,
  initialHistory,
  reduceHistory,
  resolveDestination,
  sectionDestination,
  type SectionNavigationAction,
} from "../../../apps/desktop/renderer/history";

export { BootstrapProjectionSchema, canSetInstallOnQuitPreference };

export class WindowController implements RendererFacade {
  readonly draft = new AgentDraftStore();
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
  private state: WindowSnapshot = immutable({ ...initial });
  private readonly listeners = new Set<() => void>();
  private disposers: (() => void)[] = [];
  private startPromise: Promise<void> | null = null;
  private disposed = false;
  private booting = true;
  /** The menu asked for the sidebar: the saved default does not hide it. */
  private sidebarAsked = false;
  private readonly configOrder = new ConfigurationRequestOrder();
  private browserRouteRevision = 0;
  private browserHistoryRevision = 0;
  private updateRevision = 0;
  private readonly updates: UpdateIntents;
  private readonly signin: SignIn;
  private readonly readback: Readback;
  private staleRevision = 0;
  private historyRevision = 0;
  private overflow = false;
  private refreshPending = false;
  private eventOrdinal = 0;
  private readonly automaticSetupCompletions = new Set<string>();
  private readonly refusedAutomaticSetupProofs = new Map<string, string>();
  private authWindowGeneration = -1;
  private history = initialHistory;
  private navigationRevision = 0;
  private taskSelectionRevision = 0;
  private readonly seenActions = new Set<string>();
  private sectionNavigationSequence = 0;
  private presentationRevision = 0;
  private presentationDeferred = false;
  private pendingSectionNavigation: {
    action: SectionNavigationAction;
    presentationRevision: number;
  } | null = null;
  private readonly workspaceReadbackCommands = new Map<
    string,
    WorkspaceReadbackBinding
  >();
  private readonly commands = new Map<
    string,
    { fingerprint: Promise<string>; promise: Promise<Intent> }
  >();
  // Window-local provenance and permanent consumption, never backend authority.
  private readonly edits = createEditRegistry({ snapshot: () => this.state });
  // An operation ID belongs to its original Intent even if a remount supplies
  // another label. Retain only the digest and content-free result promise.
  private readonly connectorSetupCommands = new Map<
    string,
    { fingerprint: Promise<string>; promise: Promise<Intent> }
  >();
  constructor(
    private readonly api: PreloadApi,
    private readonly persistAppearance: (value: Appearance) => void = () => {},
    private readonly persistShortcuts: (
      value: NavigationShortcuts,
    ) => void = () => {},
    private readonly compactViewport: () => boolean = () => false,
  ) {
    this.updates = createUpdateIntents({
      api: this.api,
      snapshot: () => this.state,
      dispatch: (key, payload, run) => this.dispatch(key, payload, run),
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
      navigationRevision: () => this.navigationRevision,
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
        browserRoute: () => this.browserRouteRevision,
        stale: () => this.staleRevision,
      },
      disposed: () => this.disposed,
      effects: {
        stale: () => this.stale(),
        invalidateHistory: () => this.invalidateHistory(),
        adoptHistoryContext: (context) => this.adoptHistoryContext(context),
        reconcileSignIn: () => this.signin.reconcile(),
        connection: {
          begin: () => this.connection.beginRead(),
          adopt: (data, read) => this.connection.adoptRead(data, read),
        },
        workspaceCommand: (intention) =>
          this.workspaceReadbackCommands.get(intention),
        consumeWorkspaceCommand: (intention) => {
          this.workspaceReadbackCommands.delete(intention);
          this.commands.delete(intention);
        },
      },
    });
  }
  readonly getSnapshot = (): WindowSnapshot => this.state;
  readonly subscribe = (listener: () => void): (() => void) => {
    if (this.disposed) return () => {};
    this.listeners.add(listener);
    let active = true;
    return () => {
      if (active) {
        active = false;
        this.listeners.delete(listener);
      }
    };
  };
  private patch(value: Partial<WindowSnapshot>): void {
    if (this.disposed) return;
    // main has left a chat that is gone, and so does the window: the shown
    // history entry takes the new chat, so no entry is added.
    const taskId = value.tasks ? selectionAfter(this.state, value.tasks) : null;
    if (taskId !== null) {
      const destination = { ...this.state.destination, taskId };
      this.history = reduceHistory(this.history, {
        kind: "replace",
        destination,
      });
      this.draft.select(taskId);
      value = { ...value, destination };
    }
    // Main's recovery statement is advisory and describes one document. It is
    // dropped the moment the window's own document stops being that one.
    if (
      value.configuration !== undefined ||
      value.credentialRecovery !== undefined
    ) {
      const next = { ...this.state, ...value };
      if (next.credentialRecovery && !credentialRecoveryMatches(next))
        value = { ...value, credentialRecovery: null };
    }
    // The message of an engine that keeps stopping must not lie behind a sheet.
    if (value.engine === "stopped" && this.state.engine !== "stopped")
      value = { ...value, ...closedOverlayPatch(this.state) };
    this.signin.supersedeReturnAttempt(value);
    // General configuration publication cannot overwrite this independent read.
    // Navigation retires pending reads. A settled document sample remains visible
    // across Setup/Settings until loss of its document/runtime context.
    if (
      (value.destination !== undefined &&
        this.state.signInObservation?.pending === true &&
        JSON.stringify(value.destination) !==
          JSON.stringify(this.state.destination)) ||
      (value.status !== undefined && value.status !== "current") ||
      (value.configuration !== undefined &&
        value.configuration?.status !== "ready") ||
      (value.buildId !== undefined && value.buildId !== this.state.buildId) ||
      (value.runtime !== undefined && value.runtime !== this.state.runtime) ||
      value.update?.phase === "applying"
    ) {
      this.signin.retire();
      value = { ...value, signInObservation: null };
    }
    if (
      Object.entries(value).every(
        ([key, item]) => this.state[key as keyof WindowSnapshot] === item,
      )
    )
      return;
    this.state = immutable({ ...this.state, ...value });
    for (const listener of this.listeners) listener();
    if (value.status !== undefined || taskId !== null) this.presentation();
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
          this.stale();
          return;
        }
        if (this.booting) this.readback.bufferTasks(parsed.data);
        else this.readback.adoptTasks(parsed.data);
      }),
      this.api.onRuntimeEvent((value) => this.record(value)),
      this.api.onConnectionStatus?.((value) => this.connection.adopt(value)) ??
        (() => undefined),
      this.api.onInstalledUpdateState((value) => this.adoptUpdate(value)),
      this.api.onBrowserHistoryState?.((value) => {
        const parsed = BrowserHistoryStateSchema.safeParse(value);
        if (
          parsed.success &&
          parsed.data.taskId === this.state.destination.taskId
        ) {
          this.browserHistoryRevision++;
          this.patch({ browserHistory: parsed.data });
        }
      }) ?? (() => {}),
      this.api.onBrowserRouteState((value) => {
        const parsed = BrowserRouteStatusSchema.safeParse(value);
        if (
          !parsed.success ||
          parsed.data.state !== "loaded" ||
          this.state.route !== "loaded"
        )
          this.signin.resetReads();
        this.signin.invalidate();
        if (parsed.success) {
          this.browserRouteRevision++;
          this.patch({ route: parsed.data.state });
          // Page load retires the old sample. Read the newly loaded document
          // while this step is open; the event itself is never sign-in proof.
          if (parsed.data.state === "loaded") {
            this.signin.observe();
            this.signin.scheduleReads();
          }
        }
      }),
      this.api.onTaskSurfaceState((value) => {
        const parsed = TaskSurfaceStatusSchema.safeParse(value);
        if (parsed.success && parsed.data.state === "failed") this.stale();
      }),
      this.api.onPageNotice?.((value) => this.adoptPageNotice(value)) ??
        (() => {}),
      this.api.onLayout((value) => this.hostLayout(value)),
      this.api.onShellAction((value) => this.shellAction(value)),
      this.api.onWindowState((value) => {
        const parsed = WindowStateSchema.safeParse(value);
        if (parsed.success) this.patch({ window: parsed.data });
      }),
    ];
    const browserRouteAtStart = this.browserRouteRevision;
    const browserHistoryAtStart = this.browserHistoryRevision;
    const windowAtStart = this.state.window;
    void this.api
      .pageNotice?.({ action: "read" })
      .then((value) => this.adoptPageNotice(value))
      .catch(() => {});
    const order = this.configOrder.begin();
    if (this.api.operations) {
      void this.readOperations();
      // A window nobody can see needs no refresh; it reads again once shown.
      const seen = () => {
        if (document.visibilityState !== "hidden") void this.readOperations();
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
        this.adoptHistoryContext(data.chatHistoryContext ?? null);
        if (data.connectionStatus !== undefined)
          this.connection.adoptRead(data, connectionRead);
        this.patch(
          bootstrapPatch({
            data,
            state: this.state,
            browserHistoryMoved:
              this.browserHistoryRevision !== browserHistoryAtStart,
            browserRouteMoved:
              this.browserRouteRevision !== browserRouteAtStart,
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
        const pending = this.pendingSectionNavigation;
        const pendingTaskSelection =
          pending &&
          pending.presentationRevision === this.presentationRevision &&
          this.state.tasks.tasks.some(
            (task) => task.taskId === pending.action.taskId,
          );
        if (
          this.taskSelectionRevision === 0 &&
          !pendingTaskSelection &&
          this.state.update.phase !== "applying" &&
          data.selectedTaskId !== "" &&
          this.state.tasks.tasks.some(
            (task) => task.taskId === data.selectedTaskId,
          )
        ) {
          // Before any explicit task choice, blank history cursors are startup
          // placeholders. Restore them in place without adding navigation.
          this.history = reduceHistory(this.history, {
            kind: "adopt-task",
            taskId: data.selectedTaskId,
          });
          const destination = currentDestination(this.history);
          this.draft.select(destination.taskId);
          this.patch({ destination });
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
          this.presentationRevision === 0 &&
          this.state.configuration?.status === "ready"
        ) {
          const settings = this.state.configuration.settings;
          this.patch({
            sidebar: this.sidebarAsked
              ? "full"
              : settings.general.sidebarDefault,
          });
          if (
            !this.pendingSectionNavigation &&
            settings.setup.journey.dismissed
          ) {
            this.navigate(launchDestination(settings.general.openAtLaunch));
          } else if (!this.pendingSectionNavigation) {
            // Incomplete setup always starts at Welcome. Replace the startup
            // placeholder so Back cannot reveal Home as a previous destination.
            const destination = welcomeDestination(this.state.destination);
            this.history = reduceHistory(this.history, {
              kind: "replace",
              destination,
            });
            this.patch({ destination });
          }
        }
      } catch {
        this.patch({ status: "unavailable" });
      } finally {
        this.booting = false;
        this.readback.discardBuffered();
        const pending = this.pendingSectionNavigation;
        this.pendingSectionNavigation = null;
        if (
          !pending ||
          pending.presentationRevision !== this.presentationRevision ||
          !this.applySectionNavigation(pending.action)
        )
          this.presentation();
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
    this.disposed = true;
    this.connection.retire();
    this.signin.dispose();
    this.state = immutable({ ...this.state, signInObservation: null });
    this.conversationDraft.dispose();
    this.pendingSectionNavigation = null;
    for (const dispose of this.disposers) dispose();
    this.disposers = [];
    this.listeners.clear();
  }
  private stale(): void {
    this.staleRevision++;
    this.invalidateHistory();
    if (this.booting) this.overflow = true;
    this.patch({ status: "stale", evidence: null });
  }
  private operationsReading = false;
  private async readOperations(): Promise<void> {
    if (!this.api.operations || this.operationsReading || this.disposed) return;
    this.operationsReading = true;
    try {
      const result = OperationsSnapshotSchema.parse(
        await this.api.operations(),
      );
      if (this.disposed) return;
      this.patch(operationsPatch(result));
    } catch {
      if (!this.disposed) this.patch(operationsReadFailure());
    } finally {
      this.operationsReading = false;
    }
  }
  private adoptPageNotice(value: unknown): void {
    const parsed = PageNoticeSchema.nullable().safeParse(value);
    if (parsed.success && !this.disposed)
      this.patch({ pageNotice: parsed.data });
  }
  private record(value: unknown): void {
    if (this.api.operations) return;
    const parsed = ClientEventSchema.safeParse(value);
    if (!parsed.success) {
      this.stale();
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
      if (parsed.data.phase !== "applying" && this.presentationDeferred)
        this.presentation();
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
    void this.api.pageNotice?.({ action, id }).catch(() => {});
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
    this.commands.delete(write.id);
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
  async readChatHistory(query: ChatHistoryQuery): Promise<ChatHistoryReply> {
    const before = this.state;
    const context = before.chatHistoryContext;
    const captured = this.readRevisions();
    const request = ChatHistoryQuerySchema.parse(query);
    if (
      readUnavailable(this.disposed, before, Boolean(this.api.chatHistory)) ||
      !context ||
      !this.api.chatHistory
    )
      throw new Error("CHAT_HISTORY_UNAVAILABLE");
    const raw = await this.api.chatHistory({ context, query: request });
    if (this.readSuperseded(before, context, captured))
      throw new Error("CHAT_HISTORY_STALE");
    const reply = ChatHistoryReplySchema.parse(raw);
    if (chatHistoryCrossed(reply, context, request))
      throw new Error("CHAT_HISTORY_CROSSED");
    return immutable(reply);
  }
  async selfTest(command: unknown): Promise<unknown> {
    if (this.disposed || !this.api.selfTest)
      return { ok: false, code: "SELF_TEST_UNAVAILABLE" };
    return this.api.selfTest(command);
  }
  async handoff(command: unknown): Promise<unknown> {
    if (this.disposed || !this.api.handoff)
      return { ok: false, code: "HANDOFF_UNAVAILABLE" };
    return this.api.handoff(command);
  }
  async readRetiredReplies(query: unknown): Promise<unknown> {
    const before = this.state;
    const context = before.chatHistoryContext;
    const captured = this.readRevisions();
    const request = RetiredReplyQuerySchema.parse(query);
    if (
      readUnavailable(
        this.disposed,
        before,
        Boolean(this.api.retiredReplies),
      ) ||
      !context ||
      !this.api.retiredReplies
    )
      throw new Error("RETIRED_REPLY_UNAVAILABLE");
    const raw = await this.api.retiredReplies({ context, query: request });
    if (this.readSuperseded(before, context, captured))
      throw new Error("RETIRED_REPLY_STALE");
    const reply = RetiredReplyResponseSchema.parse(raw);
    if (retiredReplyCrossed(reply, context, request))
      throw new Error("RETIRED_REPLY_CROSSED");
    return immutable(reply.result);
  }
  private readRevisions() {
    return {
      stale: this.staleRevision,
      history: this.historyRevision,
    };
  }
  private readSuperseded(
    before: WindowSnapshot,
    context: ChatHistoryContext,
    captured: ReturnType<WindowController["readRevisions"]>,
  ): boolean {
    return readSuperseded({
      disposed: this.disposed,
      before,
      now: this.state,
      context,
      captured,
      current: this.readRevisions(),
    });
  }
  private adoptHistoryContext(context: ChatHistoryContext | null): void {
    if (sameOrBothAbsent(context, this.state.chatHistoryContext)) return;
    this.invalidateHistory();
    this.signin.invalidate();
    this.patch({ chatHistoryContext: context });
    this.signin.scheduleReads();
  }
  private invalidateHistory(): void {
    this.historyRevision++;
    this.patch({ chatHistoryEpoch: this.historyRevision });
  }
  private setupCheckSequence = 0;
  // The Stop sent over each start that was then pending, by the start's intent.
  private readonly stops = new Map<string, Promise<Intent>>();
  private dispatch(
    key: string,
    payload: unknown,
    run: () => Promise<Intent>,
    setupOperationId?: string,
    retainSettlement = false,
    presentationOnly = false,
  ): Promise<Intent> {
    const admitted = () =>
      presentationOnly
        ? browserPresentationAllowed(this.state)
        : fencesNothing(key)
          ? supportExportAdmitted(this.state)
          : this.state.status === "current";
    const previous =
      this.commands.get(key) ??
      (setupOperationId
        ? this.connectorSetupCommands.get(setupOperationId)
        : undefined);
    if (previous)
      return Promise.all([previous.fingerprint, fingerprint(payload)])
        .then(
          ([before, after]) =>
            payloadConflict(key, before, after) ?? previous.promise,
        )
        .catch(() => bindingUnavailable(key));
    // The key's result before this command: the pending mark below replaces
    // it, and a refusal must not.
    const earlier = this.state.intents[key];
    const refused = admissionRefusal(key, this.disposed, admitted());
    if (refused) {
      const result = keepsUnconfirmedCancel(earlier, refused);
      this.patch(intentPatch(this.state, key, result));
      return Promise.resolve(result);
    }
    let resolve!: (result: Intent) => void;
    const promise = new Promise<Intent>((done) => {
      resolve = done;
    });
    // The latch is installed synchronously, before notification or any effect.
    const binding = fingerprint(payload);
    const retained = { fingerprint: binding, promise };
    this.commands.set(key, retained);
    if (setupOperationId)
      this.connectorSetupCommands.set(setupOperationId, retained);
    this.patch(
      pendingPatch(
        this.state,
        key,
        ordersSetupCheck(key) ? ++this.setupCheckSequence : null,
      ),
    );
    void (async () => {
      let result: Intent;
      try {
        await binding;
      } catch {
        result = keepsUnconfirmedCancel(earlier, bindingUnavailable(key));
        if (!retainSettlement) this.commands.delete(key);
        this.patch(intentPatch(this.state, key, result));
        resolve(result);
        return;
      }
      try {
        result =
          this.disposed || !admitted()
            ? staleAdmissionRefusal(key)
            : await run();
      } catch {
        result = commandOutcomeUnknown(key);
      }
      result = keepsUnconfirmedCancel(earlier, displayable(result));
      const stop = this.stops.get(key);
      this.stops.delete(key);
      result = await overtakenStart(result, stop);
      if (releasesLatch(result, retainSettlement)) this.commands.delete(key);
      this.patch(intentPatch(this.state, key, result));
      // A concurrent bootstrap read can supersede the verification response
      // while still containing its earlier settings. Read the authoritative
      // state once more after confirmed completion; never repeat the test.
      if (result.state === "applied" && isConnectorVerifyKey(key))
        void this.refresh();
      // A read may have settled behind this command's pending fence (notably
      // Back to setup). Reconsider it only after the original command settles;
      // commandAllowed still preserves every pending/unknown writer fence.
      // Navigation during a connector check cannot observe readiness while
      // that route owns its task. Sample again after the original command
      // settles; this pure query cannot replay the check or settle an effect.
      if (isConnectorVerifyKey(key) && this.signin.observationEntry()) {
        this.signin.resetReads();
        this.signin.invalidate();
        this.signin.observe();
      }
      this.signin.confirm();
      this.signin.returnAfterConfirmed();
      if (result.state === "applied" && completesSetupKey(key))
        this.completeConfirmedSetup();
      resolve(result);
    })();
    return promise;
  }
  configure(
    value: ProductConfigurationCommand,
    intention: string,
  ): Promise<Intent> {
    // Capture validated values before digest/transport awaits. Caller mutation
    // must not change the original operation or its receipt correlation.
    const admission = admitConfiguration(value, intention);
    if (admission.route === "refuse") return Promise.resolve(admission.intent);
    if (admission.route === "present-browser") return this.presentBrowser();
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
    if (overUnknown) this.commands.delete(intention);
    const sent = this.dispatch(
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
            const revision = this.navigationRevision;
            this.navigate({ area: "chatgpt", taskId: "" });
            if (
              startsSignInAttempt(command, requestedDestination) &&
              this.navigationRevision === revision + 1 &&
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
      command.kind === "connector.save-and-connect"
        ? command.operationId
        : undefined,
    );
    for (const start of overtaken) this.stops.set(start, sent);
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
    const nav = this.navigationRevision;
    return this.dispatch(intention, command, async () => {
      const build = this.state.buildId;
      const staleRevision = this.staleRevision;
      const result = ProductTaskCommandResultSchema.safeParse(
        await this.api.task(command),
      );
      if (!result.success) return taskReceiptUnknown(intention);
      const sameContext = () =>
        !this.disposed &&
        build === this.state.buildId &&
        staleRevision === this.staleRevision;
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
          navigationUnchanged: nav === this.navigationRevision,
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
    return this.dispatch("shortcuts", parsed, async () => {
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
    if (this.disposed || this.state.update.phase === "applying") return;
    if (!validNavigation(destination)) return;
    if (destination.taskId !== undefined) this.taskSelectionRevision++;
    this.presentationRevision++;
    const wasSignIn = this.signin.onEntry();
    const next = resolveDestination(this.state.destination, destination);
    if (JSON.stringify(next) === JSON.stringify(this.state.destination)) {
      if (this.state.overlay === "search" || this.state.sidebar === "overlay") {
        this.patch(closedOverlayPatch(this.state));
        this.presentation();
      }
      this.presentBrowserOnNavigation();
      return;
    }
    if (next.taskId !== this.state.destination.taskId)
      this.draft.select(next.taskId);
    this.history = reduceHistory(this.history, {
      kind: "push",
      destination: next,
    });
    this.navigationRevision++;
    this.patch(navigatePatch(this.state, next, this.history));
    this.presentation();
    this.presentBrowserOnNavigation();
    this.signin.reobserveAfterNavigation(wasSignIn);
  }
  travel(direction: -1 | 1): void {
    if (this.disposed || this.state.update.phase === "applying") return;
    if (this.state.destination.area === "chatgpt" && this.api.browserHistory) {
      const revision = this.navigationRevision;
      const historyRevision = this.browserHistoryRevision;
      const destination = this.state.destination;
      void this.api
        .browserHistory({ taskId: destination.taskId, direction })
        .then((value) => {
          if (
            this.disposed ||
            revision !== this.navigationRevision ||
            this.state.destination !== destination
          )
            return;
          const result = BrowserHistoryReplySchema.safeParse(value);
          if (!result.success) return;
          if (
            result.data.taskId === destination.taskId &&
            this.browserHistoryRevision === historyRevision
          )
            this.patch({ browserHistory: result.data });
          if (!result.data.handled) this.travelSection(direction);
        })
        .catch(() => {
          // An uncertain native navigation never triggers a second navigation.
        });
      return;
    }
    this.travelSection(direction);
  }
  private travelSection(direction: -1 | 1): void {
    if (this.disposed || this.state.update.phase === "applying") return;
    const wasSignIn = this.signin.onEntry();
    let traveled = reduceHistory(this.history, { kind: "travel", direction });
    if (traveled === this.history) return;
    // An earlier entry may name a chat that is gone since.
    if (this.readback.tasksInitialized())
      traveled = withoutGoneTask(traveled, this.state.tasks);
    this.presentationRevision++;
    const destination = currentDestination(traveled);
    if (destination.taskId !== this.state.destination.taskId)
      this.taskSelectionRevision++;
    this.draft.select(destination.taskId);
    this.history = traveled;
    this.navigationRevision++;
    this.patch(travelPatch(this.state, traveled));
    this.presentation();
    this.presentBrowserOnNavigation();
    this.signin.reobserveAfterNavigation(wasSignIn);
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
  private presentBrowser(): Promise<Intent> {
    const intention = "settings:chatgpt.present-browser:";
    return this.dispatch(
      intention,
      { kind: "chatgpt.present-browser" },
      async () => {
        const early = presentBrowserEarly(this.state, intention);
        if (early) return early;
        return presentBrowserReply(
          intention,
          ProductConfigurationResultSchema.safeParse(
            await this.api.configure({ kind: "chatgpt.present-browser" }),
          ),
        );
      },
      undefined,
      true,
      true,
    );
  }
  private presentBrowserOnNavigation(): void {
    if (!browserPresentationDue(this.state, this.disposed, this.booting))
      return;
    // Loading is not absence: only the host may decide whether open() needs
    // to create a surface, join an open, or retain the existing document.
    void this.configure(
      { kind: "chatgpt.present-browser" },
      "settings:chatgpt.present-browser:",
    );
  }
  toggleSidebar(_compact: boolean): void {
    if (this.disposed || this.state.update.phase === "applying") return;
    this.presentationRevision++;
    this.patch({
      sidebar: this.state.sidebar === "full" ? "rail" : "full",
    });
    this.presentation();
  }
  private showSidebar(): void {
    if (this.disposed || this.state.update.phase === "applying") return;
    this.sidebarAsked = true;
    this.patch({ sidebar: "full" });
    this.presentation();
  }
  private sheetsHeld(): boolean {
    return (
      this.state.update.phase === "applying" && this.state.engine !== "stopped"
    );
  }
  overlay(kind: WindowSnapshot["overlay"]): void {
    if (kind !== "none" && !sheets.includes(kind)) return;
    // Applying admission owns presentation until a newer update result settles.
    // Host layout rejects these changes too; keep both owners on the same view.
    // Only closing over a stopped engine passes, as it does there.
    const held =
      kind === "none"
        ? this.sheetsHeld()
        : this.state.update.phase === "applying";
    if (this.disposed || held) return;
    if (kind === "update" && this.api.openUpdates) {
      this.api.openUpdates();
      return;
    }
    this.presentationRevision++;
    this.patch({ overlay: kind });
    this.presentation();
  }
  dismissOverlay(): void {
    if (this.disposed || this.sheetsHeld()) return;
    this.presentationRevision++;
    this.patch(closedOverlayPatch(this.state));
    this.presentation();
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
    if (this.disposed) return;
    const state = this.state;
    // An update being applied holds the window still, but the page must not
    // stay over the message of an engine that keeps stopping.
    if (state.update.phase === "applying" && state.engine !== "stopped") {
      this.presentationDeferred = true;
      return;
    }
    this.presentationDeferred = false;
    this.api.layout(...layoutArguments(state, this.compactViewport()));
  }
  private hostLayout(value: unknown): void {
    if (!ShellLayoutSchema.safeParse(value).success) return;
    // Host projections are mirrors, never owner navigation or overlay commands.
  }
  private applySectionNavigation(action: SectionNavigationAction): boolean {
    if (
      this.disposed ||
      this.state.status !== "current" ||
      !this.readback.tasksInitialized() ||
      this.state.update.phase === "applying"
    )
      return false;
    const tasks = this.state.tasks.tasks;
    if (
      action.taskId !== "" &&
      !tasks.some((task) => task.taskId === action.taskId)
    )
      return false;
    const previous = this.state.destination;
    this.patch(closedOverlayPatch(this.state));
    this.navigate(sectionDestination(action));
    // The same destination still needs one host acknowledgement after closing
    // an overlay; navigate does not add history or publish in that case.
    if (this.state.destination === previous) {
      this.navigationRevision++;
      this.presentation();
    }
    return true;
  }
  private shellAction(value: unknown): void {
    const parsed = ShellActionSchema.safeParse(value);
    if (!parsed.success || this.seenActions.has(parsed.data.eventId)) return;
    if (this.seenActions.size >= 256)
      this.seenActions.delete(this.seenActions.values().next().value!);
    this.seenActions.add(parsed.data.eventId);
    const action = parsed.data;
    if (action.action === "navigate-section") {
      if (action.sequence <= this.sectionNavigationSequence) return;
      this.sectionNavigationSequence = action.sequence;
      if (this.booting)
        this.pendingSectionNavigation = {
          action,
          presentationRevision: this.presentationRevision,
        };
      else this.applySectionNavigation(action);
    } else if (
      action.action === "history-back" ||
      action.action === "history-forward"
    ) {
      if (!this.booting && this.state.overlay === "none")
        this.travel(action.action === "history-back" ? -1 : 1);
    } else if (action.action === "toggle-sidebar")
      this.toggleSidebar(this.compactViewport());
    else if (action.action === "show-sidebar") this.showSidebar();
    else if (action.action === "open-quick-switcher") this.overlay("search");
    else if (action.action === "close-overlay") this.dismissOverlay();
    else if (action.action === "open-updates") {
      this.overlay("update");
      this.updates.requestCheckOnOpen(this.booting);
    } else {
      if (
        action.source === "auth-window-closed" &&
        (action.action === "sign-in-returned" ||
          action.action === "open-settings") &&
        action.authWindowGeneration !== null
      ) {
        if (action.authWindowGeneration <= this.authWindowGeneration) return;
        this.authWindowGeneration = action.authWindowGeneration;
        this.signin.invalidate();
        this.signin.observe();
      }
      if (action.source === "settings-command")
        this.navigate({ area: "settings", page: "general" });
      void this.refresh();
    }
  }
}
