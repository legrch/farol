import { channels } from "../../../src/pkg/ipc/channels";
import type { ProductConfigurationSnapshot } from "../../../src/pkg/product-settings/contract";
import type { ConnectionBridge } from "../bridge/connection";
import type { DesktopAdmission } from "../host/admission";
import type { StartupStage } from "../host/single";

// What the desktop tells Go about what Farol does by itself with the
// connection: that it finished its start, and that a command was answered. Go
// resumes the saved connection and settles an unknown file mark; the desktop
// stages what came of the launch and shows what Go shows.

type Link = () => Pick<ConnectionBridge, "resume" | "seen"> | null;

type Window = Readonly<{
  isDestroyed(): boolean;
  webContents: Readonly<{ send: (channel: string) => unknown }>;
}>;

export type ConnectorResumePorts = Readonly<{
  connection: Link;
  /** What Go needs of this launch besides what it holds. */
  launch: Readonly<{
    environment: string;
    buildEnvironment: string;
    previousRunClean: boolean;
    /** False when the drifted-workspace withdrawal did not settle. */
    settled: boolean;
    /**
     * This core takes the place of one that was lost in this run of the app, so
     * Go may resume although that run did not end cleanly. Only after the lost
     * core's end was observed, and never while a Stop of the owner, or a change
     * that stops the connector, has no answer that it is done: the settings
     * then still name a running connector.
     */
    successor?: true;
  }>;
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
      // To Go `settled: false` means one thing: look after a file mark and never
      // make the plain start. So it is also said once the owner took the
      // connector over, inside the one call, which Go needs all the same.
      const mayStart = ports.launch.settled && !ports.cancelled();
      const reply = await link.resume({
        kind: "launch",
        launch: { ...ports.launch, settled: mayStart },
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
