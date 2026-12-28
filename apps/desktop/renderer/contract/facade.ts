// What a page may ask of the window.
import type {
  ProductConfigurationSnapshot,
  ProductConfigurationCommand,
} from "../../../../src/pkg/product-settings/contract";
import type { ConversationDraftStore } from "../chat/conversation/draft";
import type { WindowSnapshot, Appearance } from "./snapshot";
import type { Intent } from "./intent";
import type { ProductTaskCommand } from "../../../../src/modules/chat/contract/product-task";
import type { UpdateAction } from "../release/update/model";
import type { NavigationShortcuts } from "../../../../src/pkg/ipc/shortcuts";
import type { EngineAction } from "../../../../src/pkg/ipc/runtime";
import type { WorkspaceReadbackBinding } from "../computer/folder/access";
import type { HistoryReads } from "../chat/history/reads";
import type { ArchiveReads } from "../chat/archive/reads";
import type { Destination } from "./destination";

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
    pending: WorkspaceReadbackBinding,
  ): Intent | null;
  readonly history: HistoryReads;
  readonly archive: ArchiveReads;
  navigate(destination: Partial<Destination>): void;
  travel(direction: -1 | 1): void;
  toggleSidebar(compact: boolean): void;
  overlay(kind: WindowSnapshot["overlay"]): void;
  openUpdates(): void;
  dismissOverlay(): void;
  appearance(value: Appearance): void;
  returnToSetup(): void;
  presentation(): void;
}
