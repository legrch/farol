import type { SetupCompletionContext } from "../../../src/ui/setup-completion";
import { AuthorityTransitionReservation } from "../../../src/apps/desktop/authority-transition";
import type { PrivateConnectorKeyStore } from "../../../src/apps/desktop/connector-key-store";
import type { SecureMcpConnectorRuntime } from "../../../src/apps/desktop/secure-mcp-connector-runtime";
import type { ProductConfigurationCommand } from "../../../src/pkg/product-settings/contract";
import type {
  ChatGptConversationRecord,
  PrivateChatGptConversationStore,
} from "../../../src/apps/desktop/chatgpt-conversation-store";
import type { ChatGptTaskJournalRecord } from "../../../src/apps/desktop/chatgpt-task-journal";
import type { ChatGptSignInOutcomeDiagnostic } from "../../../src/apps/desktop/chatgpt-route";
import type { PrivateChatGptTaskJournal } from "../../../src/apps/desktop/chatgpt-task-journal";
import type { PrivateLiveTaskStore } from "../../../src/apps/desktop/live-task-store";
import type { PrivateProductAgentStore } from "../../../src/apps/desktop/product-agent-store";
import type { ProductTaskCommandResult } from "../../../src/modules/chat/contract/product-task";
import type {
  PendingChatGptAttachmentTask,
  PendingChatGptReadonlyTask,
} from "../configuration/chatgpt";
import type { ActiveCodexAgentCheck } from "../configuration/host";
import type { ProductAgentSession } from "../task/ports";
import type { QuitTrace, QuitTracePhase } from "../quit/trace";
import type { BrowserWindow, WebContentsView } from "electron";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt-route";
import { CHATGPT_HOME } from "../../../src/apps/desktop/chatgpt-page-policy";
import type { FarolModelLifecycle } from "../../../src/apps/desktop/farol-model-lifecycle";
import type { LocalRuntimeLifetime } from "../../../src/apps/desktop/local-runtime-lifetime";
import type { ProductConfigurationService } from "../../../src/apps/desktop/product-configuration";
import { shellGeometry } from "../../../src/apps/desktop/surface-layout";
import type { PendingWorkspaceEdit } from "../../../src/apps/desktop/workspace-edit";
import type { launchCodexAppServer } from "../../../src/apps/desktop/codex-app-server-process";
import type { ClientEventSchema } from "../../../src/modules/chat/contract/client-event";
import {
  defaultNavigationShortcuts,
  type NavigationShortcuts,
} from "../../../src/pkg/ipc/navigation-shortcuts";
import type {
  ShellOverlay,
  SidebarMode,
  SurfaceSection,
} from "../../../src/pkg/ipc/shell-state";
import type { z } from "zod";
import { NativeViewVisibility } from "../bridge/native-view-visibility";
import type {
  DirectChatStart,
  GoReadonlyConversation,
} from "../configuration/chatgpt";
import type { PendingWorkspacePickValue } from "../configuration/computer";
import type { DesktopGoCore } from "../go-core-host";
import type { captureChatStartupProfile } from "../go-chat-startup-profile";
import type {
  ProcessAuditCollector,
  ProcessAuditObserver,
} from "../operations/process-audit-collector";
import type { RuntimeReady } from "../runtime/ready";
import { createCell, type Cell } from "./cell";
import { createCleanups } from "./cleanups";

// Mutable host state, one factory per group of values that change together,
// never one bag for all of them. The composition creates a group, hands `set` only to the
// group's writers and lends every reader a getter, so a later write is seen at
// the moment of the read. Nothing here observes, validates or copies a value.

/** A cell that may be empty and can be claimed once. */
export type Slot<T> = Cell<T | null> &
  Readonly<{
    /** Reads and clears in one synchronous step. */
    take: () => T | null;
  }>;

export function createSlot<T>(): Slot<T> {
  const cell = createCell<T | null>(null);
  return {
    ...cell,
    take: () => {
      const value = cell.get();
      cell.set(null);
      return value;
    },
  };
}

/** Quit's diagnostic trace, the phase it reports, and the drain's verdict. */
export function quitCells() {
  return {
    /** Diagnostic only: the last stage a Quit reached, never authority. */
    trace: createCell<QuitTrace | null>(null),
    tracePhase: createCell<QuitTracePhase>("startup"),
    /**
     * Set once the drain receipt says nothing is left; lets the launcher end an
     * exit teardown that hangs (Electron 44, 2026-11-23).
     */
    drained: createCell(false),
    /**
     * The menu bar item's disposer. Quit is armed before the item exists, so
     * the exit reads it here when it runs.
     */
    menuBar: createCell<(() => void) | null>(null),
  };
}

/** The ChatGPT sign-in attempt and what Setup observed; none of it durable. */
export function signInCells() {
  return {
    /**
     * Why the LAST sign-in outcome came out the way it did (S35-R7), content
     * free: a fixed reason token, the classified page state, the duration and
     * the trigger, never a URL, page text or error message. Cleared when a new
     * sign-in surface opens, so a stale explanation is never read as this
     * attempt's. It explains an outcome; it never changes one, and recording
     * an outcome still writes nothing for "unknown".
     */
    outcome: createCell<ChatGptSignInOutcomeDiagnostic | null>(null),
    /** Explicit Setup check for the current build and browser document. */
    check: createCell<SetupCompletionContext["signInCheck"]>(null),
    /**
     * Each sign-in attempt gets the next number and its published outcome
     * carries it (S35-TA-16), so a delayed return reports the OLDER
     * generation and is told from a current one without guessing from timing.
     */
    generation: createCell(0),
    /** The attempt whose surface is open; its close takes the number. */
    openGeneration: createSlot<number>(),
  };
}

/**
 * What startup recovery read back and later commands settle: the unfinished
 * task, the deep tests and the retained conversation.
 */
export function recoveryCells() {
  return {
    task: createCell<ChatGptTaskJournalRecord | null>(null),
    /** Whether that task's observation reached the saved settings. */
    observationPersisted: createCell(false),
    deepTests: createCell<readonly ChatGptTaskJournalRecord[]>([]),
    /** False until the recorded deep tests were read back successfully. */
    deepTestsReady: createCell(false),
    conversation: createCell<ChatGptConversationRecord | null>(null),
    conversationStore: createCell<PrivateChatGptConversationStore | null>(null),
  };
}

/** The saved task registry's store and the single chain that writes it. */
export function taskCells() {
  return {
    store: createCell<PrivateLiveTaskStore | null>(null),
    /**
     * True once the saved task registry was read and restored for real; only
     * then is a stored context with no live task known to be an orphan.
     */
    registryRestored: createCell(false),
    /** Every write is appended to the promise held here, never beside it. */
    persistence: createCell<Promise<void>>(Promise.resolve()),
    /**
     * Live counters are cleared when the runtime exits; a support report made
     * after that uses the counts taken just before the exit.
     */
    countsBeforeRuntimeExit: createCell<Readonly<{
      running: number;
      waiting: number;
      failed: number;
    }> | null>(null),
  };
}

/** The Codex agent's owners; Quit takes the three that hold a process. */
export function agentCells() {
  return {
    store: createCell<PrivateProductAgentStore | null>(null),
    check: createSlot<ActiveCodexAgentCheck>(),
    session: createSlot<ProductAgentSession<ProductTaskCommandResult>>(),
    expiry: createSlot<Readonly<{ taskId: string; timer: NodeJS.Timeout }>>(),
  };
}

/** The ChatGPT task awaiting the owner, its staging and its journal. */
export function chatTaskCells() {
  return {
    readonlyTask: createCell<PendingChatGptReadonlyTask | null>(null),
    attachmentTask: createSlot<PendingChatGptAttachmentTask>(),
    stagingReady: createCell(true),
    stagingCleanups: createCleanups(),
    journal: createCell<PrivateChatGptTaskJournal | null>(null),
  };
}

/**
 * The one Secure MCP connector: its owners, the start in flight and the launch
 * resume's presentation. Startup assigns the two owners once.
 */
export function connectorCells() {
  return {
    credentialStore: createCell<PrivateConnectorKeyStore | null>(null),
    runtime: createCell<SecureMcpConnectorRuntime | null>(null),
    startInFlight: createCell<Promise<void> | null>(null),
    startCancellation: createCell<AbortController | null>(null),
    /**
     * Presentation spans workspace admission, tunnel startup and the app check.
     * It conveys no authority and is never restored from Activity or saved
     * settings.
     */
    startupChecking: createCell(true),
    /** Set by an owner command or Quit; the launch resume then stands down. */
    startupResumeCancelled: createCell(false),
  };
}

/** Which authority change runs now, and the one reservation it holds. */
export function authorityCells() {
  return {
    /**
     * F3-1b: one authority transition at a time. A command that changes
     * Computer authority holds it through its commit; a connector start and an
     * Agent admission hold it from reading the settings until they run, so
     * neither can start with authority that a concurrent change is about to
     * replace.
     */
    transitions: new AuthorityTransitionReservation(),
    activeKind: createCell<ProductConfigurationCommand["kind"] | null>(null),
  };
}

/** The one main window and whether its first presentation settled. */
export function windowCells() {
  return {
    window: createCell<BrowserWindow | null>(null),
    presentationReady: createCell(false),
  };
}

/** The preview runtime child as the shell reports it. */
export function runtimeCells() {
  return {
    ready: createCell<RuntimeReady | null>(null),
    state: createCell<"starting" | "ready" | "offline" | "failed">("starting"),
    error: createCell<string | null>(null),
    stopping: createCell(false),
    /** Runtime children this process owns, each with its owner label. */
    owned: new Map<LocalRuntimeLifetime, string>(),
  };
}

/** What the shell shows: section, selection, sidebar and overlay. */
export function surfaceCells(selectedTaskId: string) {
  return {
    section: createCell<SurfaceSection>("browser"),
    selectedTaskId: createCell<string>(selectedTaskId),
    setupOpen: createCell(true),
    checkFeedbackVisible: createCell(false),
    sidebarMode: createCell<SidebarMode>("full"),
    sidebarWidth: createCell<number>(shellGeometry.pageListDefault),
    overlay: createCell<ShellOverlay>("none"),
    browserHomeOpen: createCell(false),
    navigationShortcuts: createCell<NavigationShortcuts>({
      ...defaultNavigationShortcuts,
    }),
  };
}

/** The task page views and what the window's surfaces still wait for. */
export function viewCollections() {
  return {
    taskViews: new Map<string, WebContentsView>(),
    taskViewKinds: new Map<string, "runtime" | "chatgpt">(),
    nativeViewVisibility: new NativeViewVisibility<WebContentsView>(),
    streamControllers: new Map<string, AbortController>(),
    taskSurfaceFailures: new Map<string, string>(),
    pendingComputer: new Map<
      string,
      Extract<z.infer<typeof ClientEventSchema>, { kind: "computer.requested" }>
    >(),
  };
}

/** The ChatGPT browser host: its retained route and what a start resolved. */
export function chatHostCells() {
  return {
    route: createCell<ChatGptRoute | null>(null),
    homeUrl: createCell<string>(CHATGPT_HOME),
    e2eOrigin: createCell<string | null>(null),
    startupProfile:
      createCell<ReturnType<typeof captureChatStartupProfile>>(null),
    readonlyConversation: createCell<GoReadonlyConversation | null>(null),
    directStart: createCell<DirectChatStart | null>(null),
  };
}

/** The owners startup builds once and Quit or a command reads later. */
export function desktopCells() {
  return {
    goCore: createCell<DesktopGoCore | null>(null),
    configuration: createCell<ProductConfigurationService | null>(null),
    modelLifecycle: createSlot<FarolModelLifecycle>(),
    processAuditCollector: createCell<ProcessAuditCollector | undefined>(
      undefined,
    ),
    processAuditObserver: createCell<ProcessAuditObserver | undefined>(
      undefined,
    ),
  };
}

/**
 * The owner's pending workspace choice and edit, and the App Servers a one-off
 * host check started: the check keeps its client in a local variable, so Quit
 * can wait for it only through this set.
 */
export function workspaceCells() {
  return {
    pick: createCell<PendingWorkspacePickValue | null>(null),
    edit: createCell<PendingWorkspaceEdit | null>(null),
    hostCheckClients: new Set<
      Awaited<ReturnType<typeof launchCodexAppServer>>
    >(),
  };
}

/** Every group, built once by the host composition. */
export function hostCells(selectedTaskId: string) {
  return {
    view: windowCells(),
    run: runtimeCells(),
    surface: surfaceCells(selectedTaskId),
    views: viewCollections(),
    chat: chatHostCells(),
    desk: desktopCells(),
    work: workspaceCells(),
    taskState: taskCells(),
    agent: agentCells(),
    chatTask: chatTaskCells(),
    connector: connectorCells(),
    authority: authorityCells(),
    recovery: recoveryCells(),
    signIn: signInCells(),
    quit: quitCells(),
  };
}
