// What the window knows at one moment.
import type {
  ProductConfigurationSnapshot,
  ProductConfigurationEvidence,
} from "../../../../src/pkg/product-settings/contract";
import type { ProductTasksState } from "../../../../src/modules/chat/contract/product-task";
import type { ActivityEntry } from "../computer/activity/entry";
import type { EngineState, PageNotice } from "../../../../src/pkg/ipc/runtime";
import type {
  ConnectionStatusView,
  ConnectionRuntime,
} from "../../ipc/computer/status";
import type { CredentialRecovery } from "../../../../src/pkg/product-settings/uncertainty";
import type { SignInObservation } from "../chat/session/seen";
import type { Destination } from "./destination";
import type { InstalledUpdateView } from "../../../../src/modules/release/contract/installed";
import type { Intent } from "./intent";
import type { NavigationShortcuts } from "../../../../src/pkg/ipc/shortcuts";
import type { ReadConversationState } from "../chat/conversation/state";
import type { ChatHistoryContext } from "../../../../src/pkg/ipc/history";
import type { Sheet } from "../navigation/destinations";
import type { WindowState } from "../../../../src/pkg/ipc/shell";

export type Appearance = Readonly<{
  theme: "light" | "graphite" | "system";
  accent: "iris" | "cobalt" | "amber";
  font: "geist" | "system";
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
  readConversation: ReadConversationState | null;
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
