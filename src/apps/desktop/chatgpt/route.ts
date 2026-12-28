import type { BrowserWindow, Session, WebContents } from "electron";
import type {
  ChatGptUpdateIdleEffectGuard,
  UpdateAdmission,
} from "../../../../apps/desktop/chat/admission";
import {
  applyRouteTitle,
  createConversationUrls,
  createManualTargets,
  createRouteReset,
  routeOwnsContents,
  routeTitle,
  type ConnectionCheckDocument,
  type ConversationUrls,
  type ManualTargets,
  type TaskCancelOutcome,
} from "../../../../apps/desktop/chat/conversation";
import {
  createInstantProfilePreparer,
  type InstantProfileRefusal,
} from "../../../../apps/desktop/chat/instant";
import type { ChatGptSignInStatusObservation } from "../../../../apps/desktop/chat/observe";
import {
  createBestEffortProfilePreparer,
  type BestEffortProfileResult,
} from "../../../../apps/desktop/chat/ping";
import type { ChatGptPhysicalApi } from "../../../../apps/desktop/physical/api";
import { monotonicNow } from "./clock";
import { createUpdateClosing } from "./closing";
import { RouteDocument } from "./document";
import { gateRoutePage } from "./gate";
import type { BrowserUpdateAdmission } from "./idle";
import type { LiveRoute } from "./live";
import {
  composerHoldsContent,
  navigateDocument,
  navigationHistory,
  openTemporaryChat,
  retryFailedOpen,
  travelHistory,
  type HistoryState,
} from "./navigation";
import type { ChatGptTaskObserver } from "./observer";
import { openRouteWindow } from "./opening";
import {
  checkRouteOptions,
  protectsManualMessages,
  type ChatGptRouteOptions,
} from "./options";
import { createPhysicalView } from "./physical";
import type { ChatGptPageObservation } from "./policy";
import { createPopups, type Popups } from "./popup";
import { profilePorts } from "./profile";
import type {
  ChatGptConnectorCheckResult,
  ChatGptReadonlyTaskResult,
  ChatGptSubmissionResult,
} from "./result";
import { hardenPage, hardenSession } from "./session";
import { createSignIn, type SignIn } from "./signin";
import type { StagedChatGptAttachment } from "./staging";
import type { ChatGptOpenResult, ChatGptRouteSurface } from "./surface";
import { RouteTurns } from "./turns";
import {
  boundOpenSteps,
  observeReadiness,
  runScripts,
  watchActivity,
} from "./watch";

/**
 * One ChatGPT page of Farol: its window, its document and the turns that run in
 * it. The route keeps the state that several of its parts share, and each part
 * reads it live through the ports it is given. A turn reads from `run.ts`.
 */
export class ChatGptRoute {
  private routeWindow: ChatGptRouteSurface | null = null;
  private readonly popupWindows = new Set<BrowserWindow>();
  private routeSession: Session | null = null;
  private disposing = false;
  private taskInFlight = false;
  private opening: Promise<ChatGptOpenResult> | null = null;
  private entryUrl: string;
  private displayTitle: string;
  private updateAdmission = false;
  private signInMode = false;
  private readonly live: LiveRoute;
  private readonly popups: Popups;
  private readonly signIn: SignIn;
  private readonly turns: RouteTurns;
  private readonly physical: ReturnType<typeof createPhysicalView>;
  private readonly admission: UpdateAdmission;
  private readonly conversationUrls: ConversationUrls<WebContents>;
  private readonly manualTargets: ManualTargets;
  private readonly resetRoute: () => void;
  private readonly document: RouteDocument;
  private readonly activity: ReturnType<typeof watchActivity>;
  private readonly readiness: ReturnType<typeof observeReadiness>;
  private readonly awaitRouteOpenStep: ReturnType<typeof boundOpenSteps>;
  private readonly runTaskScript: ReturnType<typeof runScripts>;

  constructor(private readonly options: ChatGptRouteOptions) {
    this.live = this.lend();
    const reportConversation = (contents: WebContents) =>
      this.conversationUrls.report(contents);
    this.activity = watchActivity(
      this.live,
      () => this.updateAdmission,
      reportConversation,
    );
    this.document = new RouteDocument({
      live: this.live,
      opening: () => this.opening !== null,
      title: () => this.displayTitle,
      signInMode: () => this.signInMode,
      signIn: () => this.signIn,
      reportConversation,
      activity: this.activity,
    });
    this.readiness = observeReadiness(
      this.live,
      () => this.opening !== null || this.taskInFlight || this.updateAdmission,
      (reason, pageState) =>
        options.onSignInStatusDiagnostic?.({
          reason,
          opening: this.opening !== null,
          taskInFlight: this.taskInFlight,
          loading: !this.live.loaded(),
          pageState,
        }),
    );
    this.runTaskScript = runScripts(this.live, () =>
      this.turns.observationGeneration(),
    );
    this.awaitRouteOpenStep = boundOpenSteps(this.live, () => {
      if (this.signInMode) this.signIn.drop();
    });
    this.popups = createPopups(this.live, this.popupWindows, (contents) =>
      this.hardenContents(contents, false),
    );
    this.signIn = createSignIn({
      live: this.live,
      mode: () => this.signInMode,
      setMode: (mode) => {
        this.signInMode = mode;
      },
      setTitle: (title) => this.setTitle(title),
      readPage: () => this.readiness.readPage(true),
    });
    this.physical = createPhysicalView({
      live: this.live,
      session: () => this.routeSession,
      dispose: () => this.dispose(),
    });
    this.admission = this.createClosing();
    this.conversationUrls = createConversationUrls<WebContents>({
      surface: () => this.routeWindow,
      disposing: () => this.disposing,
      loaded: () => this.live.loaded(),
      entryUrl: () => this.entryUrl,
      setEntryUrl: (url) => {
        this.entryUrl = url;
      },
      e2eOrigin: () => this.options.e2eOrigin,
      homeUrl: options.homeUrl,
      changed: () => this.options.onConversationChanged,
    });
    this.manualTargets = createManualTargets<ChatGptRouteSurface>({
      surface: () => this.routeWindow,
      loaded: () => this.live.loaded(),
      documentGeneration: () => this.live.documentGeneration(),
      e2eOrigin: () => this.options.e2eOrigin,
    });
    this.turns = this.createTurns();
    this.resetRoute = createRouteReset(options.homeUrl, {
      setEntryUrl: (url) => {
        this.entryUrl = url;
      },
      setDisposing: (disposing) => {
        this.disposing = disposing;
      },
      stopActivity: () => this.activity.stop(),
      popups: () => this.popupWindows,
      forgetPopups: () => this.popups.forget(),
      surface: () => this.routeWindow,
      release: () => {
        this.routeWindow = null;
        this.document.release();
      },
      changed: () => this.options.onConversationChanged,
    });
    this.entryUrl = options.initialUrl;
    this.displayTitle = routeTitle(options.title);
    checkRouteOptions(options);
  }

  // What every part of the route reads of it, live.
  private lend(): LiveRoute {
    return {
      options: this.options,
      surface: () => this.routeWindow,
      owns: (contents) =>
        routeOwnsContents(this.disposing, this.routeWindow, contents),
      loaded: () => this.document.loaded(),
      loadFailed: () => this.document.loadFailed(),
      awaitingCommit: () => this.document.awaitingCommit(),
      documentGeneration: () => this.document.generation(),
      physicalGeneration: () => this.document.physicalGeneration(),
      disposing: () => this.disposing,
    };
  }

  private createClosing(): UpdateAdmission {
    return createUpdateClosing({
      live: this.live,
      popups: () => this.popupWindows,
      reserved: () => this.updateAdmission,
      setReserved: (reserved) => {
        this.updateAdmission = reserved;
      },
      opening: () => this.opening !== null,
      taskInFlight: () => this.taskInFlight,
      signInMode: () => this.signInMode,
      hasOpenSurface: () => this.hasOpenUpdateSurface(),
      setDisposing: (disposing) => {
        this.disposing = disposing;
      },
      stopActivity: () => this.activity.stop(),
      keepConversation: (contents) => {
        this.entryUrl =
          this.conversationUrls.capture(contents) ?? this.entryUrl;
      },
      forget: () => {
        this.routeWindow = null;
        this.popups.forget();
      },
    });
  }

  private createTurns(): RouteTurns {
    return new RouteTurns({
      live: this.live,
      activity: this.activity,
      captureTarget: () => this.manualTargets.captureTarget(),
      updateAdmitted: () => Boolean(this.updateAdmission),
      taskInFlight: () => this.taskInFlight,
      occupy: () => {
        this.signIn.exit();
        this.taskInFlight = true;
      },
      vacate: () => {
        this.taskInFlight = false;
      },
      open: () => this.open(),
      observe: () => this.observe(),
      readiness: this.readiness,
      runScript: this.runTaskScript,
      prepareInstantProfile: (...preparation) =>
        this.prepareTemporaryInstantProfile(...preparation),
      prepareCheckProfile: (...preparation) =>
        this.prepareConnectionCheckProfile(...preparation),
    });
  }

  /** The page shows nothing the owner can use; see `RouteDocument`. */
  pageLost(): boolean {
    return this.document.pageLost();
  }

  loadState(): "loading" | "loaded" | "failed" {
    return this.document.loadState();
  }

  /** The owner's "Try again": the page is loaded anew, lost or not. Says
   * whether it is. */
  reloadPage(): boolean {
    if (this.updateAdmission || this.taskInFlight || this.opening !== null)
      return false;
    if (this.routeWindow && !this.pageLost()) {
      this.routeWindow.webContents.reload();
      return true;
    }
    // Also within a sign-in, which a plain retry would leave alone.
    this.discardSurface();
    void this.open().catch(() => {});
    return true;
  }

  private discardSurface(): void {
    const failed = this.routeWindow;
    if (!failed) return;
    // A reload shows what the owner was looking at, where that is a page of
    // the home origin; a sign-in step is not replayed.
    const shown = URL.parse(failed.webContents.getURL?.() ?? "");
    if (
      shown?.origin === new URL(this.options.homeUrl).origin &&
      !shown.pathname.startsWith("/api/auth/")
    )
      this.entryUrl = shown.href;
    else if (this.signInMode) this.entryUrl = this.options.homeUrl;
    this.disposing = true;
    // Released first: its closing is no end of a sign-in.
    this.routeWindow = null;
    try {
      if (!failed.isDestroyed()) failed.destroy();
    } finally {
      this.disposing = false;
    }
  }

  /** Open browser documents may contain work outside Farol's task journal. */
  hasOpenUpdateSurface(): boolean {
    return (
      this.opening !== null ||
      this.taskInFlight ||
      (this.routeWindow !== null && !this.routeWindow.isDestroyed()) ||
      [...this.popupWindows].some((popup) => !popup.isDestroyed())
    );
  }

  /** Explicit update consent closes browser work instead of inferring DOM idle. */
  acquireUpdateClose(): Promise<BrowserUpdateAdmission> {
    return this.admission.close();
  }

  acquireUpdateIdle(
    guard?: ChatGptUpdateIdleEffectGuard,
  ): Promise<BrowserUpdateAdmission> {
    return this.admission.idle(guard);
  }

  async open(): Promise<ChatGptOpenResult> {
    if (this.updateAdmission) return { status: "unreachable" };
    if (this.opening) {
      // Owner navigation exposes the retained browser immediately while its
      // original preload completes. Protected submission surfaces still wait.
      if (!protectsManualMessages(this.options)) {
        this.routeWindow?.reveal();
        this.routeWindow?.focus();
      }
      const opened = await this.opening;
      return opened.status === "opened" ? this.open() : opened;
    }
    const retained = this.routeWindow;
    if (retained && !retained.isDestroyed()) {
      if (protectsManualMessages(this.options)) {
        if (!this.live.loaded()) return { status: "unreachable" };
        const gate = await gateRoutePage(this.live, retained.webContents);
        if (gate !== "installed") {
          if (gate === "failed" && this.live.loaded()) {
            this.document.blockUnsafe(retained.webContents);
          }
          return { status: "unreachable" };
        }
      }
      if (
        this.routeWindow !== retained ||
        retained.isDestroyed() ||
        (protectsManualMessages(this.options) && !this.live.loaded())
      ) {
        return { status: "unreachable" };
      }
      try {
        retained.reveal();
        retained.focus();
        return { status: this.live.loaded() ? "opened" : "unreachable" };
      } catch {
        return { status: "unreachable" };
      }
    }

    const opening = this.openRouteWindow();
    this.opening = opening;
    try {
      return await opening;
    } finally {
      this.releaseOpening(opening);
    }
  }

  private releaseOpening(opening: Promise<ChatGptOpenResult>): void {
    if (this.opening !== opening) return;
    this.opening = null;
    // A loaded event before this point cannot admit a sign-in read. Publish
    // again only after the original opener releases its admission latch.
    if (
      !this.live.loaded() ||
      !this.routeWindow ||
      this.routeWindow.isDestroyed()
    )
      return;
    try {
      this.document.publish("loaded");
    } catch {
      // Observers cannot turn a completed browser open into an unknown result.
    }
  }

  /** Load the existing browser profile without revealing, focusing or sending. */
  async preload(): Promise<ChatGptOpenResult> {
    if (this.updateAdmission || this.taskInFlight)
      return { status: "unreachable" };
    if (this.opening) return this.opening;
    if (this.routeWindow && !this.routeWindow.isDestroyed())
      return { status: this.live.loaded() ? "opened" : "unreachable" };
    const opening = this.openRouteWindow(false);
    this.opening = opening;
    try {
      return await opening;
    } finally {
      this.releaseOpening(opening);
    }
  }

  private openRouteWindow(reveal = true): Promise<ChatGptOpenResult> {
    return openRouteWindow(
      {
        live: this.live,
        entryUrl: () => this.entryUrl,
        title: () => this.displayTitle,
        signIn: this.signIn,
        activity: this.activity,
        useSession: (routeSession) => {
          if (this.routeSession === routeSession) return;
          this.hardenSession(routeSession);
          this.routeSession = routeSession;
        },
        adopt: (candidate) => {
          this.document.begin();
          this.routeWindow = candidate;
          this.disposing = false;
          this.hardenContents(candidate.webContents, true);
        },
        unresponsive: (candidate, value) =>
          this.document.setUnresponsive(candidate, value),
        release: (candidate) => {
          if (this.routeWindow !== candidate) return false;
          this.routeWindow = null;
          return true;
        },
        captureConversation: (contents) =>
          this.conversationUrls.capture(contents),
        retainedConversation: () => this.retainedConversationUrl(),
        awaitStep: this.awaitRouteOpenStep,
        blockUnsafe: (contents) => this.document.blockUnsafe(contents),
        opened: () => this.document.opened(),
        failed: (candidate) => this.document.openFailed(candidate),
      },
      reveal,
    );
  }

  navigationHistory(): HistoryState {
    return navigationHistory(this.live);
  }

  travelHistory(direction: -1 | 1): boolean {
    return travelHistory(this.live, direction);
  }

  /** Whether the composer holds a draft, or cannot be read as empty. */
  composerHoldsContent(appName: string): Promise<boolean> {
    return composerHoldsContent(this.live, () => this.open(), appName);
  }

  openTemporaryChat(): Promise<ChatGptOpenResult> {
    return openTemporaryChat(this.live, {
      taskInFlight: () => this.taskInFlight,
      open: () => this.open(),
      navigate: this.navigate,
    });
  }

  private readonly navigate = (
    current: ChatGptRouteSurface,
    url: string,
    deadline: number,
  ): Promise<void> =>
    navigateDocument(
      this.live,
      this.awaitRouteOpenStep,
      current,
      url,
      deadline,
    );

  /** The owner's retry of a page that failed to load. */
  retryFailedOpen(): Promise<ChatGptOpenResult> {
    return retryFailedOpen({
      held: () => ({
        updateAdmission: this.updateAdmission,
        taskInFlight: this.taskInFlight,
        // A sign-in already reported as not opened holds nothing back.
        signInMode: this.signIn.pending(),
      }),
      opening: () => this.opening,
      failedSurface: () =>
        this.document.replaceable() && this.routeWindow !== null,
      discard: () => this.discardSurface(),
      open: () => this.open(),
    });
  }

  // The explicit "Sign in" entry point (UX34-08): opens the same route as
  // `open()`, but titled for sign-in, carrying its own "Return to Farol"
  // banner, and reporting a truthful signed-in/not/unknown status exactly
  // once, when the window closes — see `onSignInOutcome` on the constructor
  // options. It never auto-closes on detecting a signed-in page: a caller that
  // also drives readonly tasks through this same route (see `runReadonlyTask`)
  // may still be mid-flow re-checking sign-in state, and only the owner's own
  // close (native or "Return to Farol") ends the sign-in surface.
  async openForSignIn(title: string): Promise<ChatGptOpenResult> {
    if (this.updateAdmission) return { status: "unreachable" };
    // "Sign in" is the owner asking for the page: a lost one is loaded anew.
    if (!this.taskInFlight && this.opening === null && this.pageLost())
      this.discardSurface();
    const attempt = this.signIn.begin(title);
    const result = await this.open();
    this.signIn.opened(attempt, result.status);
    return result;
  }

  returnFromSignIn(): boolean {
    if (!this.signInMode) return false;
    this.signIn.requestReturn();
    return true;
  }

  observe(): Promise<ChatGptPageObservation> {
    return this.readiness.observe();
  }

  // Observe only an existing loaded document; the read lives in chat/observe.
  observeSignInStatus(): Promise<ChatGptSignInStatusObservation> {
    return this.readiness.observeSignInStatus();
  }

  isCurrentSignInStatus(result: ChatGptSignInStatusObservation): boolean {
    return this.readiness.isCurrentSignInStatus(result);
  }

  // This is permission to keep observing a loading ordinary browser, never
  // authentication or permission to retry a failed/protected opener. The load
  // slot stays "failed" until DOM readiness; terminal load errors have a separate flag.
  hasPendingReadinessDocument(): boolean {
    return (
      !protectsManualMessages(this.options) &&
      !this.disposing &&
      !this.taskInFlight &&
      !this.updateAdmission &&
      !this.live.loaded() &&
      this.live.physicalGeneration() > 0 &&
      !this.live.loadFailed() &&
      this.routeWindow !== null &&
      !this.routeWindow.isDestroyed()
    );
  }

  private profilePorts(candidate: ChatGptRouteSurface, generation: number) {
    return profilePorts(
      this.live,
      {
        observationGeneration: () => this.turns.observationGeneration(),
        runScript: this.runTaskScript,
        navigate: this.navigate,
      },
      candidate,
      generation,
    );
  }

  private prepareTemporaryInstantProfile(
    candidate: ChatGptRouteSurface,
    temporary = true,
    taskDeadline = monotonicNow() + 180_000,
    operationGeneration = this.turns.observationGeneration(),
    originalDocumentCurrent?: () => boolean,
  ): Promise<InstantProfileRefusal | null> {
    return createInstantProfilePreparer(
      this.profilePorts(candidate, operationGeneration),
    )({
      homeUrl: this.options.homeUrl,
      temporary,
      taskDeadline,
      originalDocumentCurrent,
    });
  }

  // The explicit connection check only. Best effort at every step; the one
  // thing that holds the message back is a draft in the composer.
  private prepareConnectionCheckProfile(
    candidate: ChatGptRouteSurface,
    taskDeadline: number,
    operationGeneration: number,
  ): Promise<BestEffortProfileResult> {
    return createBestEffortProfilePreparer(
      this.profilePorts(candidate, operationGeneration),
    )({
      homeUrl: this.options.homeUrl,
      taskDeadline,
      // The check opened its fresh Temporary chat just before this.
      navigate: false,
    });
  }

  runReadonlyTask(
    prompt: string,
    attachments: readonly StagedChatGptAttachment[],
    observer: ChatGptTaskObserver & {
      manualDeepTest: true;
      manualSubmissionOnly: true;
    },
    profile: "ordinary",
    appTarget: Readonly<{ name: string }>,
  ): Promise<ChatGptReadonlyTaskResult | ChatGptSubmissionResult>;
  runReadonlyTask(
    prompt: string,
    attachments: readonly StagedChatGptAttachment[],
    observer: ChatGptTaskObserver & {
      readConnectorReceipt: () => Promise<boolean>;
    },
    profile: "temporary-instant" | "connector-instant",
    appTarget: Readonly<{ name: string }>,
  ): Promise<ChatGptConnectorCheckResult>;
  runReadonlyTask(
    prompt: string,
    attachments?: readonly StagedChatGptAttachment[],
    observer?: ChatGptTaskObserver,
    profile?: "ordinary" | "temporary-instant" | "connector-instant",
    appTarget?: Readonly<{ name: string }>,
  ): Promise<ChatGptReadonlyTaskResult>;
  runReadonlyTask(
    prompt: string,
    attachments: readonly StagedChatGptAttachment[] = [],
    observer: ChatGptTaskObserver = {},
    profile:
      "ordinary" | "temporary-instant" | "connector-instant" = "ordinary",
    appTarget?: Readonly<{ name: string }>,
  ): Promise<ChatGptConnectorCheckResult | ChatGptSubmissionResult> {
    return this.turns.run({
      prompt,
      attachments,
      observer,
      profile,
      appTarget,
    });
  }

  /** The page-turn epoch of this route (0 until a turn ran). */
  pageTurnEpoch(): number {
    return this.turns.epoch();
  }

  /** Holds back the Send of the turn of `epoch` until the returned release. */
  holdSend(epoch: number): () => void {
    return this.turns.hold(epoch);
  }

  cancelActiveTask(expectedEpoch?: number): Promise<TaskCancelOutcome> {
    return this.turns.cancel(expectedEpoch);
  }

  currentConversationUrl(): string | null {
    return this.conversationUrls.current();
  }

  retainedConversationUrl(): string | null {
    return this.conversationUrls.retained();
  }

  setTitle(title: string): void {
    applyRouteTitle(title, {
      remember: (next) => {
        this.displayTitle = next;
      },
      surface: () => this.routeWindow,
    });
  }

  reconcileWindowPresentation(): void {
    const presentation = this.options.windowPresentation;
    if (presentation === undefined) return;
    const candidate = this.routeWindow;
    if (
      candidate !== null &&
      candidate.kind === "window" &&
      !candidate.isDestroyed()
    ) {
      candidate.hide();
      if (presentation.mode === "secondary-visible") {
        try {
          candidate.reveal();
        } catch {
          // The exact owned window stays hidden until a later display event
          // can satisfy the secondary-display contract without fallback.
        }
      }
    }
    this.popups.reconcile();
  }

  resetConversation(): void {
    this.resetRoute();
  }

  // The host hashes this content-free physical reference; no draft or URL is
  // persisted in the Go attempt. The original closure remains the final fence.
  captureConnectionCheckDocument(): ConnectionCheckDocument | null {
    return this.manualTargets.captureDocument();
  }

  // Pin the exact existing manual document before an asynchronous UI transition.
  captureManualTaskTarget(): (() => boolean) | null {
    return this.manualTargets.captureTarget();
  }

  observeAccount() {
    return this.physical.observeAccount();
  }

  chatPhysical(): ChatGptPhysicalApi {
    return this.physical.api();
  }

  dispose(): void {
    this.disposing = true;
    this.activity.stop();
    this.popups.destroy();
    this.popups.forget();
    if (this.routeWindow && !this.routeWindow.isDestroyed()) {
      this.routeWindow.destroy();
    }
    this.routeWindow = null;
    this.routeSession = null;
    this.options.onDisposed?.();
  }

  private hardenSession(routeSession: Session): void {
    hardenSession(routeSession);
  }

  private hardenContents(
    contents: WebContents,
    tracksRouteReadiness: boolean,
  ): void {
    hardenPage(this.live, contents, {
      title: () => this.displayTitle,
      signIn: this.signIn,
      adoptPopup: this.popups.adopt,
      track: tracksRouteReadiness
        ? (allowed) => this.document.follow(contents, allowed)
        : null,
    });
  }
}
