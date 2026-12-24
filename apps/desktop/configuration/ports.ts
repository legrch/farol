import type {
  ProductConfigurationCommand,
  ProductConfigurationResult,
  ApprovedProductWorkspace,
} from "../../../src/pkg/product-settings/contract";
import type { SetupCompletionContext } from "../../../src/ui/setup-completion";
import type { StagedChatGptAttachments } from "../../../src/apps/desktop/chatgpt/staging";
import type {
  ChatGptRoute,
  ChatGptSignInBlockLedger,
  ChatGptSignInOutcomeDiagnostic,
} from "../../../src/apps/desktop/chatgpt/route";
import type {
  ChatGptTaskJournalRecord,
  ChatGptTaskJournalResult,
} from "../../../src/apps/desktop/chatgpt/record";
import type { OperationLedger } from "../chat/ledger";
import type { PreparedTasks } from "../chat/prepared";
import type { RetainedConversation } from "../chat/retained";
import type { ProductConfigurationService } from "./product";
import type { AccountObservationConfirmation } from "../chat/confirmation";
import type {
  ReadConversationClient,
  ReadConversationProjection,
} from "../bridge/conversation";
import type { RetainedAnswer } from "../bridge/retained";
import type { ChatTaskPage } from "../bridge/wire";
import type { DesktopGoCore } from "../core/host";
import type { captureChatStartupProfile } from "../chat/startup";
import type { DesktopAdmission } from "../host/admission";
import type { ReadAccountConfirmation } from "../chat/verification";

export type ChatgptConfigurationCommand = Exclude<
  Extract<ProductConfigurationCommand, { kind: `chatgpt.${string}` }>,
  {
    kind:
      | "chatgpt.run-deep-test"
      | "chatgpt.deep-test-status"
      | "chatgpt.ack-deep-test";
  }
>;

// The previews on screen: what each shows and what drives the page. Go holds the
// task itself and alone says whether it may still be sent.
export type PendingChatGptReadonlyTask = Readonly<{
  operationId: string;
  workspaceId: string;
  workspaceLabel: string;
  relativePath: string;
  bytes: number;
  contextCharacters: number;
  excludedPaths: readonly string[];
  /** As Go said it, for the preview only. */
  expiresAt: string;
  /** The saved conversation as the preview was begun over it. */
  conversationMark: number;
}>;

export type PendingChatGptAttachmentTask = Readonly<{
  operationId: string;
  attachments: StagedChatGptAttachments;
  expiresAt: string;
  /** The saved conversation as the preview was begun over it. */
  conversationMark: number;
}>;

// One window's original transport client, not a second model/task registry.
export type GoReadonlyConversation = {
  pending: PendingChatGptReadonlyTask | null;
  operationId: string;
  core: DesktopGoCore;
  client: ReadConversationClient;
  start: Promise<ProductConfigurationResult>;
};

// One window's retained inspection and first transport attempt. The Go owner
// mints the account grant, task and turn; no provider state is restored here.
export type DirectChatStart = {
  operationId: string;
  sessionId: string;
  core: DesktopGoCore;
  client: ReadConversationClient;
  confirmation: AccountObservationConfirmation<ReadConversationProjection>;
  inspection: Promise<ProductConfigurationResult>;
  start?: {
    command: Extract<
      ProductConfigurationCommand,
      { kind: "chatgpt.start-conversation" }
    >;
    promise: Promise<ProductConfigurationResult>;
  };
};

type ConversationContinuity =
  "retained" | "not_observed" | "review_required" | "unavailable";
type ConversationTaskState =
  | "completed"
  | "not_authenticated"
  | "failed_before_submit"
  | "outcome_unknown";
type ChatStartupProfile = ReturnType<typeof captureChatStartupProfile>;

// Main owns the mutable state and the helper definitions. Everything here is a
// late getter, setter or callback, bound to its real receiver at call time; the
// module copies no state and constructs no owner of its own. A constant main
// owns (map, ledger, registry) is passed by reference.
/** kept: Go did not give the preview up, so it stays; the code says why. */
export type ReadonlyDiscard =
  | Readonly<{ status: "done" }>
  | Readonly<{
      status: "kept";
      code:
        | "CHATGPT_CONVERSATION_REFUSED"
        | "CHATGPT_TASK_IN_PROGRESS"
        | "CHATGPT_TASK_REQUIRES_REVIEW";
    }>;

export type ConfigurationChatgptPorts = Readonly<{
  configuration: () => ProductConfigurationService | null;
  chatGptRoute: () => ChatGptRoute | null;
  /** Whether a connector runs or starts, as far as the desktop knows. */
  connectorServing: () => boolean;
  chatGptE2eOrigin: () => string | null;
  desktopGoCore: () => DesktopGoCore | null;
  goChatStartupProfile: () => ChatStartupProfile;
  directChatStart: () => DirectChatStart | null;
  setDirectChatStart: (value: DirectChatStart | null) => void;
  goReadonlyConversation: () => GoReadonlyConversation | null;
  setGoReadonlyConversation: (value: GoReadonlyConversation | null) => void;
  pendingChatGptReadonlyTask: () => PendingChatGptReadonlyTask | null;
  setPendingChatGptReadonlyTask: (
    value: PendingChatGptReadonlyTask | null,
  ) => void;
  pendingChatGptAttachmentTask: () => PendingChatGptAttachmentTask | null;
  setPendingChatGptAttachmentTask: (
    value: PendingChatGptAttachmentTask | null,
  ) => void;
  recoverableChatGptTask: () => ChatGptTaskJournalRecord | null;
  setRecoverableChatGptTask: (value: ChatGptTaskJournalRecord | null) => void;
  recoverableChatGptObservationPersisted: () => boolean;
  setRecoverableChatGptObservationPersisted: (value: boolean) => void;
  retainedConversation: Pick<
    RetainedConversation,
    "remove" | "refusal" | "mark" | "holds"
  >;
  operationLedger: OperationLedger;
  chatGptSignInGeneration: () => number;
  setChatGptSignInGeneration: (value: number) => void;
  chatGptSignInOpenGeneration: () => number | null;
  setChatGptSignInOpenGeneration: (value: number | null) => void;
  setChatGptSignInOutcome: (
    value: ChatGptSignInOutcomeDiagnostic | null,
  ) => void;
  selectedTaskId: () => string;
  browserHomeSurfaceOpen: () => boolean;
  setBrowserHomeSurfaceOpen: (value: boolean) => void;
  setSetupSignInCheck: (value: SetupCompletionContext["signInCheck"]) => void;
  desktopAdmission: Pick<
    DesktopAdmission,
    | "occupied"
    | "reserveAdmitted"
    | "acquire"
    | "closed"
    | "installedUpdateAdmission"
    | "quitInProgress"
  >;
  chatGptSignInBlocked: Pick<ChatGptSignInBlockLedger, "beginAttempt">;
  liveTaskRoutes: ReadonlyMap<string, ChatGptRoute>;
  readonlyAccountConfirmations: WeakMap<
    PendingChatGptReadonlyTask,
    ReadAccountConfirmation
  >;
  buildIdentity: Readonly<{ buildId: string }>;
  activeDesktopIdentity: Readonly<{ chatGptPartition: string }>;
  runtimeEnvironment: Parameters<
    typeof captureChatStartupProfile
  >[0]["environment"];
  SIGN_IN_WINDOW_TITLE: string;
  configurationFailure: (
    code: Extract<ProductConfigurationResult, { ok: false }>["error"],
  ) => ProductConfigurationResult;
  embeddedBrowserEnabled: () => boolean;
  applyLayout: () => void;
  chatGptConversationContinuity: () => ConversationContinuity;
  chatGptConversationAdmissionFailure: () => ProductConfigurationResult | null;
  retainChatGptConversation: (
    taskState: ConversationTaskState,
    finish: (page: ChatTaskPage | null) => Promise<RetainedAnswer | null>,
  ) => Promise<ConversationContinuity>;
  chatGptJournalObservation: (result: ChatGptTaskJournalResult) => unknown;
  chatGptAppPreSubmitObservation: (code: string | null) => unknown;
  chatGptAttachmentTaskPreview: (
    pending: PendingChatGptAttachmentTask,
  ) => Readonly<Record<string, unknown>>;
  chatGptReadonlyTaskPreview: (
    pending: PendingChatGptReadonlyTask,
  ) => Readonly<Record<string, unknown>>;
  discardPreparedReadonlyTask: (
    pending: PendingChatGptReadonlyTask,
  ) => Promise<ReadonlyDiscard>;
  readonlyAccountCurrent: (
    pending: PendingChatGptReadonlyTask,
    route: ChatGptRoute,
    core: DesktopGoCore,
  ) => Promise<boolean>;
  selectedChatGptAttachmentPaths: () => Promise<
    readonly string[] | "cancelled" | "invalid"
  >;
  selectedWorkspaceFile: (
    workspace: ApprovedProductWorkspace,
    labels: Readonly<{ title: string; buttonLabel: string }>,
  ) => Promise<string | "cancelled" | "invalid">;
  workspaceReadFailure: (code: string) => ProductConfigurationResult;
  captureChatStartupProfile: typeof captureChatStartupProfile;
  preparedTasks: PreparedTasks;
  ReadConversationClient: typeof ReadConversationClient;
  AccountObservationConfirmation: typeof AccountObservationConfirmation;
  ReadAccountConfirmation: typeof ReadAccountConfirmation;
}>;
