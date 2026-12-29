// The Ping of the ChatGPT app: the test from Home and Settings. One per window
// runs at a time, and what it came to outlives the page that asked.
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { commandAllowed } from "../../command/admission/allowed";

export type Steps = NonNullable<Intent["connectionCheck"]>["steps"];
export type State = Readonly<{
  phase: "idle" | "preparing" | "testing" | "done" | "refused" | "unknown";
  code: string | null;
  operationId: string | null;
  // What the Ping did at each best-effort step; only for a Ping that ran now.
  steps?: Steps | undefined;
  // The connection a Ping was made on; its success speaks of no other.
  connection?: string;
}>;
export const idle: State = { phase: "idle", code: null, operationId: null };

const owners = new WeakMap<
  RendererFacade,
  {
    state: State;
    running: boolean;
    listeners: Set<() => void>;
  }
>();
export function pingOwner(facade: RendererFacade) {
  let value = owners.get(facade);
  if (!value) {
    value = { state: idle, running: false, listeners: new Set() };
    owners.set(facade, value);
  }
  return value;
}
// What a Ping reaches: the app, the tunnel, its running client and the folders.
export function connectionOf(snapshot: WindowSnapshot) {
  if (snapshot.configuration?.status !== "ready") return "";
  const { computer, connectors } = snapshot.configuration.settings;
  const connector = connectors.secureMcp;
  return JSON.stringify([
    connector.chatgptApp?.name ?? null,
    connector.tunnelId,
    connector.generation,
    connector.runtime?.state ?? null,
    connector.runtime?.runtimeGeneration ?? null,
    computer.generation,
  ]);
}
/** Presentation only. Both controls issue the SAME explicit original command.
 * Main and Go select/validate bootstrap or fresh status. An attachment, previous
 * setup completion, local health or a renderer result cannot authorize Send. */
export async function runExplicitConnectionTest(
  facade: RendererFacade,
): Promise<Intent> {
  const active = pingOwner(facade);
  const id = "connection-test";
  if (active.running)
    return { id, state: "refused", code: "CONNECTION_TEST_IN_PROGRESS" };
  // Owner checks are unlimited: an earlier unconfirmed ping never blocks a new
  // one. Each ping is a fresh operation; the earlier one is never re-sent.
  const publish = (state: State) => {
    active.state = state;
    for (const listener of active.listeners) listener();
  };
  const snapshot = facade.getSnapshot();
  if (!commandAllowed(snapshot, "connector.test-connection")) {
    publish({
      phase: "refused",
      code: "CONNECTION_CHECK_HOST_NOT_READY",
      operationId: null,
    });
    return {
      id,
      state: "refused",
      code: "CONNECTION_CHECK_HOST_NOT_READY",
    };
  }
  active.running = true;
  const connection = connectionOf(snapshot);
  const operationId = crypto.randomUUID();
  const intentId = `connection-test:run:${operationId}`;
  publish({ phase: "preparing", code: null, operationId });
  try {
    const result = await facade.configure(
      {
        kind: "connector.test-connection",
        operationId,
        taskId: snapshot.destination.taskId,
      },
      intentId,
    );
    const uncertain =
      result.state === "unknown" ||
      result.state === "pending" ||
      result.code === "CONNECTION_CHECK_OUTCOME_UNKNOWN" ||
      result.code === "SETTINGS_WRITE_FAILED" ||
      (result.state === "applied" && result.code !== null);
    publish({
      phase: uncertain
        ? "unknown"
        : result.state === "applied"
          ? "done"
          : "refused",
      code: result.code ?? null,
      operationId,
      connection,
      steps:
        result.state === "applied" ? result.connectionCheck?.steps : undefined,
    });
    return uncertain && result.state !== "unknown"
      ? { ...result, state: "unknown" }
      : result;
  } catch {
    publish({
      phase: "unknown",
      code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
      operationId,
    });
    return {
      id: intentId,
      state: "unknown",
      code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
    };
  } finally {
    active.running = false;
  }
}

// Keep exported caller names compatible, not their retired Deep Test/repair
// behavior. Neither path can silently reconnect, select another app, or retry.
export const runManualConnectionPrompt = runExplicitConnectionTest;
export const runFreshConnectionTest = runExplicitConnectionTest;
