import { withinQuitDeadline, type OwnedCloser } from "../quit/drain";
import { goCoreQuitClosers } from "../go-core-quit-closers";
import type { DesktopGoCore } from "../core/host";
import type { Cleanups } from "./cleanups";

// Quit's collection step: every owned child the drain must wait for, gathered
// in the order main always gathered them. It takes the one-shot owners out of
// main's slots as it goes (each `take` reads and clears its slot at the moment
// the step runs, never at construction), so a child that unregisters itself
// afterwards is still drained and a second collection finds nothing. The
// synchronous effects (starting to discard the staged attachment, disposing the
// hosts, clearing the expiry timer) happen at the same points relative to the
// closers they feed. Nothing here awaits: the closers are returned for the drain
// to run concurrently.

type Closeable = Readonly<{ close: () => Promise<void> }>;

export type CollectPorts = Readonly<{
  /** False when a startup step is still in flight or failed; see Sequence. */
  startupConfirmed: () => boolean;
  installedUpdates: Readonly<{ close: () => Promise<void> }>;
  /** What the core's own close may take at the end of the drain. */
  coreCloseReserveMs: number;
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
  /** Whether Go was told of this Quit and admits nothing new. */
  told: () => Promise<boolean>;
  toldQuitBudgetMs: number;
  desktopGoCore: () => DesktopGoCore | null;
  /** Waits for the admitted turns' ends and the live tasks' commands, drains
   * the registry and takes no more; see task/remote. */
  closeTaskSaves: (deadlineAt: number) => Promise<void>;
  /** The barrier of the task saves: every admitted command has ended. */
  commandsEnded: (deadlineAt: number) => Promise<void>;
  taskSaveQuitBudgetMs: number;
  connectorStartInFlight: () => Promise<void> | null;
  startupConnectionChecking: () => boolean;
  connectorStartQuitBudgetMs: number;
  /** Asks for the owner's Stop anew where one has no answer that it is done. */
  settleConnectorStops: (
    stop: () => ReturnType<DesktopGoCore["connection"]["stop"]>,
  ) => Promise<void>;
  /** Rejects while a Stop the owner asked for has no answer that it is done. */
  connectorStopsEnded: () => Promise<void>;
  flushOperationsLog: () => Promise<void>;
  takeModelLifecycle: () => Readonly<{ stop: () => Promise<void> }> | null;
  takeRouteB: () => Closeable | null;
  takeRelay: () => Closeable | null;
  disposeChatGptRoutes: () => void;
  disposeRuntimeTaskViews: () => void;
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
    // Also covers a discard whose slot was already cleared, one that failed
    // earlier in this process and one that a command admitted before Quit
    // still starts: the commands end first, then the removals are read.
    const saveDeadline = () =>
      Math.min(context.deadlineAt, ports.now() + ports.taskSaveQuitBudgetMs);
    closers.push({
      name: "attachment-staging",
      close: async () => {
        await ports.commandsEnded(saveDeadline());
        await ports.stagingCleanups.settled();
      },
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
    const core = ports.desktopGoCore();
    // A start under way, or one the launch may still begin, is given its own
    // budget, so that the core has time to close behind it.
    const startDeadlineAt =
      core &&
      (ports.connectorStartInFlight() ||
        ports.startupConnectionChecking() ||
        core.connection.seen?.starting)
        ? Math.min(
            context.deadlineAt,
            ports.now() + ports.connectorStartQuitBudgetMs,
          )
        : undefined;
    // Only Go starts the connector, so without a core there is none to stop.
    const beforeCore: OwnedCloser | null = core && {
      name: "connector",
      close: async () => {
        // A core that does not answer is asked to stop all the same.
        await withinQuitDeadline(
          ports.told(),
          Math.min(context.deadlineAt, ports.now() + ports.toldQuitBudgetMs),
          "quit_facts_unconfirmed",
        ).catch(() => undefined);
        const deadlineAt = startDeadlineAt ?? context.deadlineAt;
        // What an earlier client held up may be over. Whatever comes of it, the
        // connector is stopped, and what is still open is asked below.
        await ports
          .settleConnectorStops(() =>
            core.connection.stop("renewed", deadlineAt),
          )
          .catch(() => undefined);
        const stopped = await core.connection.stop("quit", deadlineAt);
        if (stopped.status !== "done")
          throw new Error("CONNECTOR_STOP_UNCONFIRMED");
        // Quit keeps the saved connection for the next clean start, so one the
        // owner wanted stopped must not look clean.
        await withinQuitDeadline(
          ports.connectorStopsEnded(),
          deadlineAt,
          "CONNECTOR_STOP_UNCONFIRMED",
        );
      },
    };
    // The routes are disposed and Route B is closed below, which starts the end
    // of its turns; the wait is for their own reports and the commands those
    // queue, then `task.registry.drain`, all ahead of the core's close. The
    // one budget leaves the core time to close behind a turn or a save that
    // never ends.
    const taskSaves: OwnedCloser = {
      name: "live-task-saves",
      close: () => ports.closeTaskSaves(saveDeadline()),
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
          ? async () => {
              // Go removes the attachment copies: it answers that first.
              await ports.stagingCleanups.settled().catch(() => undefined);
              await ports.flushOperationsLog().catch(() => undefined);
              await core.close();
            }
          : null,
        () => ports.now() < context.deadlineAt,
        startDeadlineAt,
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
    step("runtime-stop", ports.stopRuntime);
    return closers;
  };
}
