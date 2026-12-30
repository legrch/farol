import type {
  ConnectionRuntime,
  ConnectionStatusView,
} from "../ipc/computer/status";
import { connectionChecking, connectionRuntime } from "../connector/projection";
import {
  connectionFacts,
  connectionState,
  connectionTone,
  connectionWords,
  type ConnectionTone,
} from "../ipc/computer/tone";
import { liveRuntime } from "../ipc/computer/live";
import type { ProductConfigurationSnapshot } from "../ipc/configuration/contract";
import { menuBarIconState } from "./tray";

// The native menu bar item at startup. Hidden tests own no visible status
// item, so nothing is created unless `enabled`. Creation runs inside the
// caller's startup boundary and answers the disposer; main keeps that owner
// and registers it for will-quit, so a Quit during the next startup step
// still closes the item. Commands route through the same app functions as the
// application menu.

type MenuBarState = ConnectionStatusView["state"];
type Dispose = () => void;
type MenuBarConnection = Readonly<{
  state: MenuBarState;
  tone: ConnectionTone;
  label: string;
}>;

/** The window's reading of the connection, from main's own facts. */
export function menuBarConnection(
  view: Readonly<{ state: MenuBarState }>,
  runtime: ConnectionRuntime,
  configuration: ProductConfigurationSnapshot | null,
  buildId: string,
  // What the window hears of as its connection check.
  looking: boolean,
  limited: boolean,
): MenuBarConnection {
  const ready = configuration?.status === "ready" ? configuration : null;
  const state = connectionState(
    connectionFacts({
      runtime,
      saved: ready?.settings.connectors.secureMcp.runtime?.state,
      current:
        ready !== null && liveRuntime(ready, buildId, runtime === "running"),
      limited,
      checking: looking,
      transport: view.state,
    }),
  );
  return {
    state: view.state,
    tone: connectionTone(state),
    label: connectionWords[state],
  };
}

/** Main's facts, read from their owners each time the item is shown. */
export function menuBarReading(
  owners: Readonly<{
    status: () => Readonly<{ state: MenuBarState }>;
    core: () =>
      | (NonNullable<Parameters<typeof connectionRuntime>[0]> &
          Readonly<{ limitedSession: boolean }>)
      | null;
    startupChecking: () => boolean;
    admission: () => boolean;
    configuration: () => ProductConfigurationSnapshot | null;
    buildId: string;
  }>,
): () => MenuBarConnection {
  return () => {
    const core = owners.core();
    return menuBarConnection(
      owners.status(),
      connectionRuntime(core, owners.startupChecking()),
      owners.configuration(),
      owners.buildId,
      connectionChecking(owners.startupChecking, owners.admission),
      core?.limitedSession === true,
    );
  };
}

export type MenuBarPorts = Readonly<{
  enabled: boolean;
  boundary: (create: () => Dispose) => Promise<Dispose>;
  create: (
    actions: Readonly<{
      open: () => void;
      current: () => void;
      quit: () => void;
    }>,
    status: () => Readonly<{
      label: string;
      icon: ReturnType<typeof menuBarIconState>;
      current: string | null;
    }>,
  ) => Dispose;
  reopen: () => void;
  runningTask: () => Readonly<{ taskId: string; label: string }> | null;
  showTask: (taskId: string) => void;
  quit: () => void;
  connection: () => MenuBarConnection;
  attached: (state: MenuBarState) => boolean;
}>;

export async function startMenuBar(
  ports: MenuBarPorts,
): Promise<Dispose | null> {
  if (!ports.enabled) return null;
  return ports.boundary(() =>
    ports.create(
      {
        open: () => {
          ports.reopen();
        },
        current: () => {
          const task = ports.runningTask();
          if (task) ports.showTask(task.taskId);
          ports.reopen();
        },
        quit: () => {
          ports.quit();
        },
      },
      () => {
        const status = ports.connection();
        const attached = ports.attached(status.state);
        return {
          label: "Farol · " + status.label,
          icon: menuBarIconState(status.tone, attached),
          current: ports.runningTask()?.label ?? null,
        };
      },
    ),
  );
}

/** Starts the menu bar item and registers its disposer for will-quit. */
export async function attachMenuBar(
  ports: MenuBarPorts,
  app: Readonly<{ once: (event: "will-quit", listener: Dispose) => unknown }>,
): Promise<Dispose | null> {
  const disposeMenuBar = await startMenuBar(ports);
  if (disposeMenuBar) {
    app.once("will-quit", disposeMenuBar);
  }
  return disposeMenuBar;
}
