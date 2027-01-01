import { ConnectionBridge } from "../../apps/desktop/engine/bridge/computer/connection";
import type { Client } from "../../apps/desktop/engine/bridge/client";
import type {
  ComputerConnectorObserved,
  Context,
  Json,
  Outcome,
} from "../../apps/desktop/engine/bridge/wire";

/**
 * The desktop's own link to the connector over a scripted Go, which starts and
 * stops at once. `running` is what the next observation shows.
 */
export function scriptedConnection(
  options: Readonly<{
    stops: "done" | "unknown";
    stopped: (kind: string) => void;
    resumed: (signal: unknown) => void;
  }>,
) {
  const context: Context = {
    profileId: "profile",
    backendGeneration: "backend",
  };
  const go = { running: false };
  let sequence = 0;
  const state = { sequence: "1", served: "none", document: "{}" };
  const answers: Record<string, (body: Record<string, unknown>) => unknown> = {
    "computer.connector.observe": () => {
      sequence += 1;
      return {
        sequence: String(sequence),
        running: go.running,
        unresolved: false,
        starting: false,
        busy: false,
        reserved: false,
        restoring: false,
        keepsStopping: false,
        restarts: [{ atMillis: "1" }],
        reports: [],
      } satisfies ComputerConnectorObserved;
    },
    "computer.connector.start": () => {
      go.running = true;
      return { status: "done", state };
    },
    "computer.connector.stop": ({ kind }) => {
      options.stopped(kind as string);
      if (options.stops === "done") go.running = false;
      return { status: options.stops, state };
    },
    "computer.resume.signal": (signal) => {
      options.resumed(signal);
      return { status: "done", outcome: "skipped" };
    },
  };
  const client = {
    verifiedContext: context,
    request: (async (
      method: string,
      body: Json,
      { id, operationId }: { id: string; operationId?: string },
    ) =>
      ({
        status: "ok",
        requestId: id,
        ...(operationId ? { operationId } : {}),
        context,
        data: answers[method]!(body as Record<string, unknown>),
      }) as Outcome) as Client["request"],
  };
  return {
    go,
    link: new ConnectionBridge(client, { refresh: async () => undefined }),
  };
}

/**
 * The one launch of a real core, as the desktop tells it, that allows no start:
 * Go looks at the approved folders and withdraws the checks of those gone.
 */
export function launchFolders(
  core: Readonly<{
    client: Client;
    documents: ConstructorParameters<typeof ConnectionBridge>[1];
  }>,
) {
  return new ConnectionBridge(core.client, core.documents).resume({
    kind: "launch",
    launch: {
      environment: "preview",
      buildEnvironment: "preview",
      previousRunClean: true,
      mayStart: false,
    },
  });
}
