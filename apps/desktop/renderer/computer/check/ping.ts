// The Ping of the ChatGPT app: one test message. One per window runs at a time,
// and what it came to outlives the page that asked.
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { commandAllowed } from "../../command/admission/allowed";

export type State = Readonly<{
  phase: "idle" | "sending" | "done" | "refused" | "unknown";
  code: string | null;
  operationId: string | null;
  // The connection a Ping was sent on; its success speaks of no other.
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
/** Shows the ChatGPT home surface and asks main to send one test message.
 * The Ping is done at the click: it waits for no answer and judges none. */
export async function runExplicitConnectionTest(
  facade: RendererFacade,
): Promise<Intent> {
  const active = pingOwner(facade);
  const id = "connection-test";
  if (active.running)
    return { id, state: "refused", code: "CONNECTION_TEST_IN_PROGRESS" };
  // An earlier unconfirmed Ping never blocks a new one. Each is a fresh
  // operation; the earlier one is never sent again.
  const publish = (state: State) => {
    active.state = state;
    for (const listener of active.listeners) listener();
  };
  const snapshot = facade.getSnapshot();
  if (!commandAllowed(snapshot, "connector.test-connection")) {
    publish({ phase: "refused", code: null, operationId: null });
    return { id, state: "refused", code: null };
  }
  active.running = true;
  const connection = connectionOf(snapshot);
  const operationId = crypto.randomUUID();
  const intentId = `connection-test:run:${operationId}`;
  publish({ phase: "sending", code: null, operationId });
  try {
    facade.navigate({
      area: "chatgpt",
      taskId: "",
      ...(snapshot.destination.area === "setup"
        ? { connectionCheckReturn: true as const }
        : {}),
    });
    const result = await facade.configure(
      { kind: "connector.test-connection", operationId },
      intentId,
    );
    const uncertain =
      result.state === "unknown" ||
      result.state === "pending" ||
      result.code === "CONNECTION_CHECK_OUTCOME_UNKNOWN";
    publish({
      phase: uncertain
        ? "unknown"
        : result.state === "applied"
          ? "done"
          : "refused",
      code: result.code,
      operationId,
      connection,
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
