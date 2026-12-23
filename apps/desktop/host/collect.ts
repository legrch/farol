import { withinQuitDeadline, type OwnedCloser } from "../quit/drain";
import type { SecureMcpConnectorRuntime } from "../connector/runtime";
import { discardChatGptAttachments } from "../../../src/apps/desktop/chatgpt/staging";
import { goCoreQuitClosers } from "../go-core-quit-closers";
import type { DesktopGoCore } from "../core/host";
import type { Cell } from "./cell";
import type { Cleanups } from "./cleanups";
import { observeOperation } from "../operations/observe";
import type { OperationsStore } from "../operations/store";
import type { SavedChatBridgeRuntime } from "../runtime/bridge";

// Quit's collection step: every owned child the drain must wait for, gathered
// in the order main always gathered them. It takes the one-shot owners out of
// main's slots as it goes (each `take` reads and clears its slot at the moment
// the step runs, never at construction), so a child that unregisters itself
// afterwards is still drained and a second collection finds nothing. The
// synchronous effects (starting to discard the staged attachment, disposing the
// hosts, clearing the expiry timer, aborting the connector start) happen at the
// same points relative to the closers they feed. Nothing here awaits: the
// closers are returned for the drain to run concurrently.

type Closeable = Readonly<{ close: () => Promise<void> }>;

export type CollectPorts = Readonly<{
  /** False when a startup step is still in flight or failed; see Sequence. */
  startupConfirmed: () => boolean;
  installedUpdates: Readonly<{ close: () => Promise<void> }>;
  /** What the core's own close may take at the end of the drain. */
  coreCloseReserveMs: number;
  statePaths: () => Readonly<{ attachmentStaging: string }>;
  takeAttachmentTask: () => Readonly<{ operationId: string }> | null;
  /** Every discard of staged attachments this process started. */
  stagingCleanups: Cleanups;
  takeAgentCheck: () => Readonly<{
    host: { dispose(): void };
    client: Closeable;
  }> | null;
  takeProductAgent: () => Readonly<{
    expiryTimer?: NodeJS.Timeout | null | undefined;
    host: { dispose(): void };
    client: Closeable;
  }> | null;
  takePersistedProductAgentExpiry: () => Readonly<{
    timer: NodeJS.Timeout;
  }> | null;
  hostCheckClients: Iterable<Closeable>;
  secureMcpConnectorRuntime: () => SecureMcpConnectorRuntime | null;
  desktopGoCore: () => DesktopGoCore | null;
  savedBridge: Pick<Cell<SavedChatBridgeRuntime | null>, "get" | "set">;
  /** No task turn is admitted from this call on. */
  stopTaskAdmission: () => void;
  /** Waits for the admitted turns' ends and the live tasks' commands, drains
   * the registry and takes no more; see task/remote. */
  closeTaskSaves: (deadlineAt: number) => Promise<void>;
  taskSaveQuitBudgetMs: number;
  connectorStartInFlight: () => Promise<void> | null;
  startupConnectionChecking: () => boolean;
  connectorStartCancellation: () => { abort(): void } | null;
  connectorStartQuitBudgetMs: number;
  stopAndConfirmComputerMcp: (
    connector: SecureMcpConnectorRuntime,
    inFlightStart: Promise<void> | null,
    core: DesktopGoCore | null,
    savedChat: SavedChatBridgeRuntime | null,
    reason: undefined,
    originalStopParent: undefined,
    quitStartDeadlineAt: number | undefined,
  ) => Promise<void>;
  operationsStore: () => OperationsStore;
  takeModelLifecycle: () => Readonly<{ stop: () => Promise<void> }> | null;
  takeRouteB: () => Closeable | null;
  takeRelay: () => Closeable | null;
  disposeChatGptRoutes: () => void;
  disposeRuntimeTaskViews: () => void;
  ownedLocalRuntimes: Iterable<readonly [Closeable, string]>;
  stopRuntime: () => void;
  now: () => number;
}>;

export function quitCollect(
  ports: CollectPorts,
): (context: Readonly<{ deadlineAt: number }>) => readonly OwnedCloser[] {
  return (context) => {
    const closers: OwnedCloser[] = [
      { name: "installed-updater", close: () => closeUpdater() },
    ];
    // What such a step opened, or may still open, is not proven collected.
    if (!ports.startupConfirmed()) {
      closers.push({
        name: "startup",
        close: () => Promise.reject(new Error("quit_startup_unconfirmed")),
      });
    }
    // A synchronous teardown that throws must not lose the closers of the
    // other owners. It becomes one rejecting closer, so the drain stays
    // unconfirmed and every remaining child still gets its close request.
    const step = (name: string, run: () => void): void => {
      try {
        run();
      } catch (error) {
        const failure =
          error instanceof Error ? error : new Error("quit_teardown_failed");
        closers.push({ name, close: () => Promise.reject(failure) });
      }
    };
    // Before any owner is touched, so that nothing is admitted behind the
    // wait for the admitted turns.
    step("task-admission", ports.stopTaskAdmission);
    const attachmentTask = ports.takeAttachmentTask();
    if (attachmentTask) {
      // Tracked like every other discard; the closer below reports a failure.
      void ports.stagingCleanups
        .track(async () =>
          discardChatGptAttachments(
            ports.statePaths().attachmentStaging,
            attachmentTask.operationId,
          ),
        )
        .catch(() => undefined);
    }
    // Also covers a discard whose slot was already cleared, and one that failed
    // earlier in this process.
    closers.push({
      name: "attachment-staging",
      close: () => ports.stagingCleanups.settled(),
    });
    const agentCheck = ports.takeAgentCheck();
    if (agentCheck) {
      step("agent-check-host", () => {
        agentCheck.host.dispose();
      });
      closers.push({
        name: "agent-check",
        close: () => agentCheck.client.close(),
      });
    }
    const productAgent = ports.takeProductAgent();
    const persistedExpiry = ports.takePersistedProductAgentExpiry();
    if (persistedExpiry) clearTimeout(persistedExpiry.timer);
    if (productAgent?.expiryTimer) clearTimeout(productAgent.expiryTimer);
    if (productAgent) {
      step("product-agent-host", () => {
        productAgent.host.dispose();
      });
      closers.push({
        name: "product-agent",
        close: () => productAgent.client.close(),
      });
    }
    for (const client of ports.hostCheckClients) {
      closers.push({ name: "host-check", close: () => client.close() });
    }
    const connector = ports.secureMcpConnectorRuntime();
    const core = ports.desktopGoCore();
    const savedChat = ports.savedBridge.get();
    const quitStartDeadlineAt =
      connector &&
      (ports.connectorStartInFlight() || ports.startupConnectionChecking())
        ? Math.min(
            context.deadlineAt,
            ports.now() + ports.connectorStartQuitBudgetMs,
          )
        : undefined;
    ports.connectorStartCancellation()?.abort();
    let beforeCore: OwnedCloser | null = null;
    if (connector) {
      const inFlightStart = ports.connectorStartInFlight();
      beforeCore = {
        name: "connector",
        close: async () => {
          try {
            await ports.stopAndConfirmComputerMcp(
              connector,
              inFlightStart,
              core,
              savedChat,
              undefined,
              undefined,
              quitStartDeadlineAt,
            );
          } finally {
            // Even an unconfirmed MCP drain must close account admission.
            // close() waits for already admitted work; it does not cancel Send
            // or turn the rejected connector close into a confirmed drain.
            if (savedChat) {
              await savedChat.close();
              if (ports.savedBridge.get() === savedChat)
                ports.savedBridge.set(null);
            }
          }
        },
      };
    } else if (savedChat) {
      ports.savedBridge.set(null);
      beforeCore = {
        name: "saved-chat-bridge",
        close: () => savedChat.close(),
      };
    }
    // The routes are disposed and Route B is closed below, which starts the end
    // of its turns; the wait is for their own reports and the commands those
    // queue, then `task.registry.drain`, all ahead of the core's close. The
    // one budget leaves the core time to close behind a turn or a save that
    // never ends.
    const taskSaves: OwnedCloser = {
      name: "live-task-saves",
      close: () =>
        ports.closeTaskSaves(
          Math.min(
            context.deadlineAt,
            ports.now() + ports.taskSaveQuitBudgetMs,
          ),
        ),
    };
    let updaterClose: Promise<void> | undefined;
    // With a core the updater ends through it, so its close has until the
    // reserve for the core's own close: a download being verified is still
    // retained. Past that it is cut off and Quit is not drained.
    const closeUpdater = () =>
      (updaterClose ??= core
        ? withinQuitDeadline(
            Promise.resolve().then(() => ports.installedUpdates.close()),
            context.deadlineAt - ports.coreCloseReserveMs,
            "UPDATE_QUIT_DEADLINE_EXPIRED",
          ).catch((error: unknown) => {
            core.updates.cut();
            throw error;
          })
        : ports.installedUpdates.close());
    closers.push(
      ...goCoreQuitClosers(
        beforeCore,
        core
          ? () =>
              observeOperation(
                ports.operationsStore(),
                { source: "You", kind: "hub.stop", target: {} },
                () => core.close(),
              )
          : null,
        () => ports.now() < context.deadlineAt,
        quitStartDeadlineAt,
        taskSaves,
        core ? closeUpdater : null,
      ),
    );
    const model = ports.takeModelLifecycle();
    if (model) {
      closers.push({ name: "model-endpoint", close: () => model.stop() });
    }
    const routeB = ports.takeRouteB();
    if (routeB) closers.push({ name: "route-b", close: () => routeB.close() });
    const relay = ports.takeRelay();
    if (relay)
      closers.push({ name: "caller-relay", close: () => relay.close() });
    step("chat-routes", ports.disposeChatGptRoutes);
    step("task-views", ports.disposeRuntimeTaskViews);
    for (const [lifetime, name] of ports.ownedLocalRuntimes) {
      closers.push({ name, close: () => lifetime.close() });
    }
    step("runtime-stop", ports.stopRuntime);
    return closers;
  };
}
