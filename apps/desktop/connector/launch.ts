import { channels } from "../../../src/pkg/ipc/channels";
import type { ProductConfigurationSnapshot } from "../../../src/pkg/product-settings/contract";
import type {
  ConnectionBridge,
  ConnectionSeen,
} from "../bridge/computer/connection";
import type { ComputerConnectorRestart } from "../bridge/wire";
import type { DesktopAdmission } from "../host/admission";
import type { StartupStage } from "../host/single";
import type { ConnectorStops } from "./stops";

// What the desktop tells Go about what Farol does by itself with the
// connection: that it finished its start, and that a command was answered. Go
// resumes the saved connection and settles an unknown file mark; the desktop
// stages what came of the launch and shows what Go shows.

type Link<Calls extends keyof ConnectionBridge = "resume" | "seen"> =
  () => Pick<ConnectionBridge, Calls> | null;

type Window = Readonly<{
  isDestroyed(): boolean;
  webContents: Readonly<{ send: (channel: string) => unknown }>;
}>;

export type ConnectorResumePorts = Readonly<{
  connection: Link<"resume" | "stop">;
  /** What Go needs of this launch besides what it holds. */
  launch: Readonly<{
    environment: string;
    buildEnvironment: string;
    previousRunClean: boolean;
    /** False when the drifted-workspace withdrawal did not settle. */
    settled: boolean;
  }>;
  stops: Pick<ConnectorStops, "settle" | "answered" | "launch">;
  /**
   * This core takes the place of one that was lost in this run of the app, whose
   * end was observed. `ran`: the connector ran under one of those, and no Stop
   * of the owner or of the folder flow was done since, so Go may resume although
   * no clean end is known.
   */
  replaced: Readonly<{ ran: boolean }> | null;
  /** The starts of a lost connector that the cores before this one made. */
  restarts: readonly ComputerConnectorRestart[];
  /** The owner took the connector over, or Quit claimed the run. */
  cancelled: () => boolean;
  desktopAdmission: Pick<DesktopAdmission, "closed" | "quitInProgress">;
  startupStage: (stage: StartupStage) => void;
  window: () => Window | null;
  startConnectorTransportWatch: () => void;
  /** The owner write: the launch-time connection check is over. */
  finishConnectionCheck: () => void;
}>;

export async function startConnectorResume(
  ports: ConnectorResumePorts,
): Promise<void> {
  const notifyConfigurationChanged = () => {
    const current = ports.window();
    if (
      !ports.desktopAdmission.quitInProgress &&
      current &&
      !current.isDestroyed()
    )
      current.webContents.send(channels.configurationChanged);
  };
  try {
    const link = ports.connection();
    // Without a core there is nothing to tell, and nothing to resume.
    if (!link || ports.desktopAdmission.closed())
      ports.startupStage("connector-resume-skipped");
    else {
      if (!ports.cancelled())
        await ports.stops.settle(() => link.stop("renewed"));
      // To Go `settled: false` means one thing: look after a file mark and never
      // make the plain start. So it is also said once the owner took the
      // connector over, inside the one call, which Go needs all the same.
      const mayStart =
        ports.launch.settled && ports.stops.answered() && !ports.cancelled();
      const reply = await link.resume({
        kind: "launch",
        launch: {
          ...ports.launch,
          // A start that the clean run before this one allows counts as well.
          ...ports.stops.launch(
            ports.replaced !== null &&
              (ports.replaced.ran || ports.launch.previousRunClean),
          ),
          ...(ports.restarts.length ? { restarts: ports.restarts } : {}),
          settled: mayStart,
        },
      });
      const outcome = reply.answer?.outcome;
      ports.startupStage(
        outcome === "started"
          ? "connector-resumed"
          : outcome === "skipped" ||
              outcome === "passed" ||
              outcome === "waiting"
            ? "connector-resume-skipped"
            : reply.status === "unknown"
              ? "connector-resume-failed"
              : "connector-resume-refused",
      );
    }
    notifyConfigurationChanged();
    ports.startConnectorTransportWatch();
  } finally {
    ports.finishConnectionCheck();
    notifyConfigurationChanged();
  }
}

/**
 * The starts of a lost connector that a lost core leaves to the next one. A core
 * that ended before it was told of those before it says none: they stand.
 */
export function countedRestarts(
  seen: Pick<ConnectionSeen, "restarts"> | undefined,
  before: readonly ComputerConnectorRestart[],
): readonly ComputerConnectorRestart[] {
  return seen?.restarts.length ? seen.restarts : before;
}

/** A snapshot with what Go says now about the connection and is never saved. */
export function withGoSays(
  snapshot: ProductConfigurationSnapshot,
  link: ReturnType<Link>,
): ProductConfigurationSnapshot {
  const seen = link?.seen;
  if (snapshot.status !== "ready" || !seen) return snapshot;
  const { earlierClient, keepsStopping } = seen;
  if (!earlierClient && !keepsStopping) return snapshot;
  return {
    ...snapshot,
    ...(earlierClient ? { earlierClient } : {}),
    ...(keepsStopping ? { keepsStopping } : {}),
  };
}

/**
 * Every product command: once it was answered Go looks again, because it may
 * have left a file mark or ended one. Over a mark the reply says what Go does
 * about it.
 */
export function answeredCommands(connection: Link) {
  return async function around<
    T extends { snapshot: ProductConfigurationSnapshot },
  >(run: () => Promise<T>): Promise<T> {
    let reply: T;
    try {
      reply = await run();
    } finally {
      void connection()?.resume({ kind: "answered" });
    }
    const snapshot = withGoSays(reply.snapshot, connection());
    if (
      snapshot.status === "ready" &&
      snapshot.settings.setup.computer.outcomeUnknown
    )
      return {
        ...reply,
        snapshot: {
          ...snapshot,
          folderCheck: connection()?.seen?.folder ?? "checking",
        },
      };
    return snapshot === reply.snapshot ? reply : { ...reply, snapshot };
  };
}
