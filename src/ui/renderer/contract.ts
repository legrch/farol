import type { ArchiveReads } from "../../../apps/desktop/renderer/chat/archive/reads";
import type { PageNotice, PageNoticeRequest } from "../../pkg/ipc/runtime";
import type { UpdatesProjection } from "../../../apps/desktop/renderer/updates/contract";
import type { OperationEntry } from "../../../apps/desktop/renderer/operations-contract";
import type {
  ConnectionRuntime,
  ConnectionStatusView,
} from "../../../apps/desktop/renderer/status";
import type { NavigationShortcuts } from "../../pkg/ipc/shortcuts";
import type { ConversationDraftStore } from "./conversation-draft";
import type { ConnectorSetupReceipt } from "../../pkg/product-settings/connector-setup-receipt";
import type { CredentialRecovery } from "../../pkg/product-settings/uncertainty";
import type {
  ProductConfigurationCommand,
  ProductConfigurationEvidence,
  ProductConfigurationSnapshot,
} from "../../pkg/product-settings/contract";
import type {
  ProductTaskCommand,
  ProductTasksState,
} from "../../modules/chat/contract/product-task";
import type {
  InstalledUpdateCommand,
  InstalledUpdateView,
} from "../../modules/release/contract/installed";
import type { WindowState } from "../../pkg/ipc/shell";
import type { EngineAction, EngineState } from "../../pkg/ipc/runtime";
import type { ChatHistoryContext } from "../../pkg/ipc/history";
import type { HistoryPage } from "../../../apps/desktop/renderer/chat/history/list";
import type {
  HistoryAnswer,
  HistoryKey,
} from "../../../apps/desktop/renderer/chat/history/read";

/** F0 is a window-local presentation facade, not the Desktop/Core wire API. */
export type PreloadApi = Readonly<{
  openUpdates?(): void;
  publishUpdates?(value: UpdatesProjection): void;
  onUpdatesCommand?(listener: (value: unknown) => void): () => void;
  settleUpdates?(value: { sequence: number }): void;
  /** With the revision held, the reply carries no log while that stands. */
  operations?(known?: string): Promise<unknown>;
  selfTest?(command: unknown): Promise<unknown>;
  /** With settle, read behind every change of the settings under way. */
  bootstrap(settle?: true): Promise<unknown>;
  engine?(action: EngineAction): Promise<unknown>;
  configure(command: ProductConfigurationCommand): Promise<unknown>;
  chatHistory?(request: unknown): Promise<unknown>;
  retiredReplies?(request: unknown): Promise<unknown>;
  task(command: ProductTaskCommand): Promise<unknown>;
  installedUpdate(
    command: InstalledUpdateCommand,
    operationId?: string,
  ): Promise<unknown>;
  settleUpdateDirect?(settlement: {
    operationId: string;
    outcome: "applied" | "refused" | "unknown";
  }): void;
  setNavigationShortcuts(shortcuts: unknown): Promise<unknown>;
  layout(
    section: string,
    taskId: string,
    setupOpen: boolean,
    feedback: boolean,
    sidebar: string,
    overlay: string,
    sidebarWidth?: number,
  ): void;
  onConfigurationChanged(listener: () => void): () => void;
  onTasksState(listener: (value: unknown) => void): () => void;
  onRuntimeEvent(listener: (value: unknown) => void): () => void;
  onConnectionStatus?(listener: (value: unknown) => void): () => void;
  onInstalledUpdateState(listener: (value: unknown) => void): () => void;
  onBrowserRouteState(listener: (value: unknown) => void): () => void;
  browserHistory?(request: {
    taskId: string;
    direction: -1 | 1;
  }): Promise<unknown>;
  onBrowserHistoryState?(listener: (value: unknown) => void): () => void;
  onTaskSurfaceState(listener: (value: unknown) => void): () => void;
  pageNotice?(request: PageNoticeRequest): Promise<unknown>;
  onPageNotice?(listener: (value: unknown) => void): () => void;
  onLayout(listener: (value: unknown) => void): () => void;
  onShellAction(listener: (value: unknown) => void): () => void;
  onWindowState(listener: (value: unknown) => void): () => void;
}>;
import type {
  SettingsPage,
  SetupStep,
  HomeView,
  NavigationArea,
  Sheet,
} from "../../../apps/desktop/renderer/navigation-destinations";
export type {
  SettingsPage,
  SetupStep,
  HomeView,
} from "../../../apps/desktop/renderer/navigation-destinations";
export type Destination = Readonly<{
  area: NavigationArea;
  page: SettingsPage;
  taskId: string;
  homeView?: HomeView;
  homeSelection?: Readonly<{
    kind: "task" | "activity" | "attention";
    id: string;
    turnId?: string;
  }> | null;
  setupStep?: SetupStep;
  /** Window-local return path for the explicitly started connection check. */
  connectionCheckReturn?: true;
  activityId?: string | null;
  /** Workspace presentation selection only; never an active Computer binding. */
  workspaceId?: string | null;
}>;
export type UpdateAction =
  | "check"
  | "download"
  | "skip"
  | "later"
  | "restart"
  | "restart-confirmed"
  | "notice-seen";
export type Intent = Readonly<{
  id: string;
  state: "pending" | "applied" | "refused" | "unknown";
  code: string | null;
  /** Current dispatcher promise only; not a settlement or authority receipt. */
  inFlight?: true;
  /** What the owner stopped or dismissed themselves: no failure. */
  cancelled?: true;
  /** A later read showed what an unconfirmed settings write left. */
  savedValueRead?: true;
  /** UI access observation; the original transport outcome is preserved. */
  workspaceReadback?: Readonly<{
    requestId: number;
    originalCode: string | null;
  }>;
  /** What a support export saved, whatever became of the settings since. */
  supportFile?: Readonly<{
    fileName: string;
    bytes: number;
    withoutCore?: true;
  }>;
  /** Original command progress, independent of ambient snapshot ordering. */
  connectorSetup?: ConnectorSetupReceipt;
  /** This explicit check's result, never a current-document or account grant. */
  chatGptReadiness?: Extract<
    ProductConfigurationEvidence,
    { kind: "chatgpt.readiness" }
  >;
  /** A Full check's result is retained until the window acknowledges it. */
  deepTestRetained?: true;
  /** The earlier ChatGPT task whose unread result was just read. */
  retainedTask?: string;
  /** What an explicit Ping did at each best-effort step; never a grant. */
  connectionCheck?: Readonly<{
    steps: NonNullable<
      Extract<
        ProductConfigurationEvidence,
        { kind: "connector.connection-check" }
      >["steps"]
    >;
  }>;
  connectorAttempt?: Readonly<{
    method: "computer.connector.open";
    requestId: string;
    operationId: string;
    outcome: "known" | "unknown";
  }>;
  /** When a start refused for the number made lately is admitted again. */
  retryAtMillis?: string;
}>;
export type ActivityEntry = Readonly<{
  /** Current host writer still owns this exact lifecycle; not durable proof. */
  inFlight?: true;
  lifecycle?: OperationEntry["lifecycle"];
  source?: OperationEntry["source"];
  outcome?: OperationEntry["outcome"];
  target?: OperationEntry["target"];
  durationMs?: number | null;
  operationRef?: Extract<
    OperationEntry,
    { schema: "farol.operation/2" }
  >["operationRef"];
  subjectRef?: Extract<
    OperationEntry,
    { schema: "farol.operation/2" }
  >["subjectRef"];
  exit?: Extract<OperationEntry, { schema: "farol.operation/2" }>["exit"];
  executionFacts?: Extract<
    OperationEntry,
    { schema: "farol.operation/2" }
  >["executionFacts"];
  nativeRefusalReason?: Extract<
    OperationEntry,
    { schema: "farol.operation/2" }
  >["nativeRefusalReason"];
  auditDetails?: Extract<
    OperationEntry,
    { schema: "farol.operation/2" }
  >["auditDetails"];
  id: string;
  taskId: string;
  turnId: string;
  generation: number;
  label: string;
  kind: string;
  at: number;
  phase: string | null;
  operation: string | null;
  code: string | null;
}>;
export type Appearance = Readonly<{
  theme: "light" | "graphite" | "system";
  accent: "iris" | "cobalt" | "amber";
  font: "geist" | "system";
}>;
/** Transient content-free read; never an effect receipt or saved readiness. */
export type SignInObservation = Readonly<{
  observationId: string;
  buildId: string;
  counter: number;
  pending: boolean;
  state: "authenticated" | "signed_out" | "unknown";
  binding: Extract<
    ProductConfigurationEvidence,
    { kind: "chatgpt.sign-in-status" }
  >["binding"];
}>;
export type WindowSnapshot = Readonly<{
  status: "starting" | "current" | "stale" | "unavailable" | "incompatible";
  environment: "preview" | "dev" | "owner-preview";
  buildId: string | null;
  installedVersion: Readonly<{
    version: string;
    buildVersion: string | null;
    builtAt: string;
    sourceCommit: string;
    sourceDirty: boolean;
  }> | null;
  configuration: ProductConfigurationSnapshot | null;
  tasks: ProductTasksState;
  activity: readonly ActivityEntry[];
  /** Current host work, independent of journal reads; never connection proof. */
  connectionChecking?: boolean;
  activityDiagnostics?: Readonly<{
    readPending?: boolean;
    readIncomplete?: boolean;
    corruptLines: number;
    writeFailures: number;
    droppedEntries?: number;
    unrecordedUncertainEntries?: number;
    unmappedCodes?: number;
    rejectedMetadata?: number;
  }>;
  runtime: "starting" | "ready";
  /** Absent until main said it: running. */
  engine?: EngineState;
  /** The restarts of the engine that have finished. */
  engineRestarts?: number;
  /** The last read did not come back: what it last said may be old. */
  readFailed?: boolean;
  independentSession?: boolean;
  connectionStatus?: ConnectionStatusView;
  /** What this core observes of the connector; absent reads as not running. */
  connectionRuntime?: ConnectionRuntime | undefined;
  /**
   * Main's in-memory statement that it can still settle the credential fence
   * of exactly this generation and revision. Advisory presentation only: it
   * never authorizes a command, and main re-validates every retry.
   */
  credentialRecovery?: CredentialRecovery | null;
  /**
   * Window-local: the fence identity each save-and-connect retry named when it
   * was sent, by intent id. Never persisted, never sent back as authority.
   */
  recoveryRetries?: Readonly<Record<string, CredentialRecovery>>;
  route: "loading" | "loaded" | "failed";
  /** What main says about the embedded page, above it. */
  pageNotice?: PageNotice | null;
  signInObservation: SignInObservation | null;
  /** Presentation context only; never evidence that sign-in succeeded. */
  setupSignInReturn?: Destination | null;
  /** Window-owned explicit check, bound to the authenticated document sample. */
  setupSignInCheck?: Readonly<{
    buildId: string;
    binding: NonNullable<SignInObservation["binding"]>;
  }> | null;
  update: InstalledUpdateView;
  intents: Readonly<Record<string, Intent>>;
  /** Window-local attempt order; historical refusals cannot override a newer check. */
  setupCheckOrder?: Readonly<Record<string, number>>;
  shortcuts: NavigationShortcuts;
  workspaceEditDelivery: string | null;
  /** Edits whose result delivery this window has seen recorded. */
  deliveredEdits?: readonly string[];
  readConversation:
    import("./read-conversation-state").ReadConversationState | null;
  directChatPreview: Readonly<{
    intention: string;
    buildId: string;
    revision: number;
    value: Extract<
      ProductConfigurationEvidence,
      { kind: "chatgpt.chat-account-preview" }
    >;
  }> | null;
  setupReturn?: Destination | null;
  chatHistoryContext: ChatHistoryContext | null;
  /** Local invalidation counter, not a backend revision or restored authority. */
  chatHistoryEpoch: number;
  /** Window-retained command receipt; not backend recovery or Send authority. */
  readPreview: Readonly<{
    prepareIntention: string;
    evidenceIntention: string;
    buildId: string;
    revision: number;
    value: Extract<
      ProductConfigurationEvidence,
      { kind: "chatgpt.readonly-task-preview" }
    >;
  }> | null;
  evidence: Readonly<{
    revision: number;
    value: ProductConfigurationEvidence;
  }> | null;
  destination: Destination;
  back: boolean;
  forward: boolean;
  browserHistory?: Readonly<{
    taskId: string;
    back: boolean;
    forward: boolean;
  }>;
  sidebar: "full" | "rail" | "overlay";
  overlay: "none" | Sheet;
  window: WindowState;
  appearance: Appearance;
  /** Legacy has no authenticated generation/sequence or general operation query. */
  capabilities: Readonly<{
    incarnation: false;
    sequence: false;
    operationQuery: "workspace-edit-only";
    overlayAcknowledgement: false;
  }>;
}>;
/** Request-owned native bootstrap result; cached presentation never creates one. */
export type NativeRefreshResult =
  | Readonly<{
      status: "adopted";
      requestId: number;
      buildId: string;
      computerId: string;
      generation: number;
      configuration: Extract<ProductConfigurationSnapshot, { status: "ready" }>;
      evidence: null;
      /** The read asked to be behind every change was so. */
      settled?: boolean;
    }>
  | Readonly<{
      status: "unqualified";
      reason:
        | "superseded"
        | "disposed"
        | "malformed"
        | "transport-unknown"
        | "incompatible"
        | "not-current"
        | "not-adopted";
    }>;
export interface RendererFacade {
  selfTest?(command: unknown): Promise<unknown>;
  readonly conversationDraft: ConversationDraftStore;
  getSnapshot(): WindowSnapshot;
  subscribe(listener: () => void): () => void;
  configure(
    command: ProductConfigurationCommand,
    intention: string,
  ): Promise<Intent>;
  markDeepTestUnconfirmed(operationId: string): void;
  task(command: ProductTaskCommand, intention: string): Promise<Intent>;
  update(action: UpdateAction, noticeKey?: string): Promise<Intent>;
  setAutomaticDownloads(enabled: boolean): Promise<Intent>;
  observeWorkspaceEdit(operationId: string): Promise<Intent>;
  acknowledgeWorkspaceEdit(operationId: string): Promise<Intent>;
  shortcuts(value: NavigationShortcuts): Promise<Intent>;
  refresh(): Promise<void>;
  /** Try again or Quit, of an engine that keeps stopping. */
  engine?(action: EngineAction): Promise<void>;
  refreshSignInStatus?(): void;
  answerPageNotice?(action: "open" | "again" | "dismiss", id: number): void;
  refreshReadback?(): Promise<NativeRefreshResult>;
  /** Releases a folder check that a later read could not confirm. */
  lapseFolderCheck?(intention: string): void;
  reconcileWorkspaceReadback?(
    receipt: NativeRefreshResult,
    intention: string,
    pending: import("../workspace").WorkspaceReadbackBinding,
  ): Intent | null;
  listChatHistory(offset: number): Promise<HistoryPage>;
  readChatHistory(offset: number, key: HistoryKey): Promise<HistoryAnswer>;
  readonly archive: ArchiveReads;
  navigate(destination: Partial<Destination>): void;
  travel(direction: -1 | 1): void;
  toggleSidebar(compact: boolean): void;
  overlay(kind: WindowSnapshot["overlay"]): void;
  dismissOverlay(): void;
  appearance(value: Appearance): void;
  returnToSetup(): void;
  presentation(): void;
}
