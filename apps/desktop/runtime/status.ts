import path from "node:path";
import type { NativeImage } from "electron";
import type { ChatGptRoute } from "../chatgpt/route";
import type {
  ChatGptSignInBlockLedger,
  ChatGptSignInOutcomeDiagnostic,
} from "../chatgpt/profile/signin";
import type { ChatGptTaskJournalRecord } from "../chatgpt/record";
import type { readRuntimeBuildIdentity } from "../host/boot/build";
import type { e2eBudget } from "../configuration/fault";
import type { DesktopIdentity } from "../host/settings";
import type { ProductTasksState } from "../ipc/task/task";
import type { ProductConfigurationService } from "../configuration/product";
import type { EngineState, RuntimeState } from "../ipc/shell/runtime";
import type { CredentialRecovery } from "../ipc/configuration/uncertainty";
import type { WindowState } from "../ipc/shell/state";
import type { DesktopGoCore } from "../core/host";
import type { RuntimeReady } from "./start";
import { withGoSays } from "../connector/launch";
import type { ConnectionRuntime } from "../ipc/computer/status";

// The renderer's runtime status: the bootstrap payload the renderer reads once
// at load and the product mark. Main keeps every owner: each `let` there is a
// late getter here, read afresh at every call, and the const owners are shared
// by reference. Nothing in this module holds state of its own or assigns any of
// main's, so no cell is needed. The payload keeps every field and its order:
// the runtime is this process, so the embedded versions are this process's, and
// it has no error to report.

/**
 * The engine as the owner of its restart knows it. Whoever changes the state
 * also sends the window the configuration notice, so that it reads the
 * bootstrap again. `restarted` is not kept: within a bounded time the state
 * returns to `running`.
 */
export type EnginePort = Readonly<{
  state(): EngineState;
  /**
   * The restarts that have finished in this run. It grows with every change to
   * `restarted`, so that a window tells a new restart from one it has seen.
   */
  restarts(): number;
  /** One more start of an engine that was given up on; asked only then. */
  retry(): void;
}>;

export type RuntimeStatusPorts = Readonly<{
  runtime: () => RuntimeReady | null;
  runtimeState: () => RuntimeState;
  engine: EnginePort;
  desktopGoCore: () => Pick<
    DesktopGoCore,
    "connection" | "historyContext" | "limitedSession"
  > | null;
  configuration: () => Pick<ProductConfigurationService, "snapshot"> | null;
  selectedTaskId: () => string;
  chatGptRoute: () => Pick<
    ChatGptRoute,
    "loadState" | "navigationHistory"
  > | null;
  liveTaskRoutes: ReadonlyMap<string, Pick<ChatGptRoute, "navigationHistory">>;
  recoverableChatGptTask: () => ChatGptTaskJournalRecord | null;
  chatGptSignInOutcome: () => ChatGptSignInOutcomeDiagnostic | null;
  chatGptSignInBlocked: Pick<ChatGptSignInBlockLedger, "current">;
  nativeImage: Readonly<{ createFromPath: (file: string) => NativeImage }>;
  directory: string;
  env: Readonly<Record<string, string | undefined>>;
  versions: Readonly<{ node: string; electron: string }>;
  productName: string;
  bundleId: string;
  activeDesktopIdentity: DesktopIdentity;
  buildIdentity: ReturnType<typeof readRuntimeBuildIdentity>;
  demoMode: boolean;
  legacySetupTestMode: boolean;
  compiledGoCore: unknown;
  WORKSPACE_EDIT_ACK_HOLD_ENV: string;
  WORKSPACE_EDIT_ACK_HOLD_INVALID: string;
  e2eBudget: typeof e2eBudget;
  productTasksState: () => ProductTasksState;
  currentConnectionStatus: () => unknown;
  connectionRuntime: () => ConnectionRuntime;
  /** The fenced document main can still settle, or null; read afresh. */
  credentialRecovery: () => CredentialRecovery | null;
  chatGptConversationState: () => unknown;
  currentWindowState: () => WindowState;
}>;

export function createRuntimeStatus(ports: RuntimeStatusPorts) {
  const {
    runtime,
    runtimeState,
    engine,
    desktopGoCore,
    configuration,
    selectedTaskId,
    chatGptRoute,
    liveTaskRoutes,
    recoverableChatGptTask,
    chatGptSignInOutcome,
    chatGptSignInBlocked,
    nativeImage,
    directory,
    env,
    versions,
    productName,
    bundleId,
    activeDesktopIdentity,
    buildIdentity,
    demoMode,
    legacySetupTestMode,
    compiledGoCore,
    WORKSPACE_EDIT_ACK_HOLD_ENV,
    WORKSPACE_EDIT_ACK_HOLD_INVALID,
    e2eBudget,
    productTasksState,
    currentConnectionStatus,
    connectionRuntime,
    credentialRecovery,
    chatGptConversationState,
    currentWindowState,
  } = ports;

  function bootstrap() {
    const connection = desktopGoCore()?.connection ?? null;
    const seen = connection?.seen;
    const snapshot = withGoSays(
      configuration()?.snapshot() ?? {
        status: "error",
        error: "SETTINGS_READ_FAILED",
      },
      connection,
    );
    const taskState = productTasksState();
    return {
      schema: 3,
      chatHistoryContext: desktopGoCore()?.historyContext ?? null,
      productName,
      bundleId,
      environment: activeDesktopIdentity.environment,
      displayName: activeDesktopIdentity.displayName,
      displayEdition: activeDesktopIdentity.displayEdition,
      applicationId: activeDesktopIdentity.applicationId,
      build: buildIdentity,
      demoMode,
      legacySetupTestMode,
      configuration:
        snapshot.status === "ready" && seen?.step
          ? {
              ...snapshot,
              connectionStep: seen.step,
              ...(seen.outcome ? { connectionOutcome: seen.outcome } : {}),
            }
          : snapshot,
      runtimeState: runtimeState(),
      engine: engine.state(),
      engineRestarts: engine.restarts(),
      independentSession: desktopGoCore()?.limitedSession === true,
      browserRouteState:
        selectedTaskId() === ""
          ? { state: chatGptRoute()?.loadState() ?? "loading" }
          : undefined,
      browserHistoryState: {
        taskId: selectedTaskId(),
        back: false,
        forward: false,
        ...(selectedTaskId() === ""
          ? chatGptRoute()
          : liveTaskRoutes.get(selectedTaskId())
        )?.navigationHistory(),
      },
      connectionStatus: currentConnectionStatus(),
      connectionRuntime: connectionRuntime(),
      credentialRecovery: credentialRecovery(),
      runtimeError: null,
      runtimeIdentity: runtime()?.identity ?? null,
      embeddedNode: runtime() ? versions.node : null,
      embeddedElectron: versions.electron,
      taskRevision: taskState.revision,
      tasks: taskState.tasks,
      selectedTaskId: selectedTaskId(),
      partition: activeDesktopIdentity.runtimePartition,
      chatgptPartition: activeDesktopIdentity.chatGptPartition,
      chatgptRecoveryPending: recoverableChatGptTask() !== null,
      chatgptConversationState: chatGptConversationState(),
      updateChannel: buildIdentity.updateChannel,
      nativeFilesystem: true,
      nativeAgent: false,
      // The fixed Git verifiers exist only in the explicit legacy build.
      gitVerificationAvailable: compiledGoCore === null,
      liveProvider: false,
      windowState: currentWindowState(),
      chatgptSignInBlocked: chatGptSignInBlocked.current(),
      chatgptSignInOutcome: chatGptSignInOutcome(),
      // The renderer cannot read this process's environment, and one E2E
      // scenario needs it to: the acknowledgement of a guarded edit is sent
      // from the renderer, so only the renderer can fail to send it. This is
      // the one number that seam needs, under the same double gate as the
      // reply fault, and it is null in every production build because the
      // lane variable is unset. It carries no authority and names nothing
      // else. See configuration/fault.ts for the family.
      e2eWorkspaceEditAckHold: e2eBudget(
        env,
        WORKSPACE_EDIT_ACK_HOLD_ENV,
        WORKSPACE_EDIT_ACK_HOLD_INVALID,
      ),
    };
  }

  function desktopBrandImage() {
    const icon = nativeImage.createFromPath(
      path.join(
        directory,
        activeDesktopIdentity.environment === "dev"
          ? "farol-dev-mark.png"
          : activeDesktopIdentity.environment === "owner-preview"
            ? "farol-preview-mark.png"
            : "farol-mark.png",
      ),
    );
    if (icon.isEmpty()) throw new Error("DESKTOP_BRAND_IMAGE_INVALID");
    return icon;
  }

  return {
    bootstrap,
    desktopBrandImage,
  };
}
