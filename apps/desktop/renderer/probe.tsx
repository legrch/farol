import { useEffect, useRef, useSyncExternalStore } from "react";
import type {
  RendererFacade,
  Intent,
  WindowSnapshot,
} from "../../../src/ui/renderer/contract";
import { commandAllowed } from "../../../src/ui/renderer/command-eligibility";
import { chatGptPreSubmitRemedy } from "../../../src/ui/remedy";
import { engineDown } from "../../../src/pkg/ipc/runtime";

type Steps = NonNullable<Intent["connectionCheck"]>["steps"];
type State = Readonly<{
  phase: "idle" | "preparing" | "testing" | "done" | "refused" | "unknown";
  code: string | null;
  operationId: string | null;
  // What the Ping did at each best-effort step; only for a Ping that ran now.
  steps?: Steps | undefined;
  // The connection a Ping was made on; its success speaks of no other.
  connection?: string;
}>;
const idle: State = { phase: "idle", code: null, operationId: null };

// "Sent · temporary: yes · model: Instant · personalization: set". The Ping is
// a success with notes: a step that could not be done never stops it.
const modelWord: Readonly<Record<Steps["model"], string>> = {
  instant: "Instant",
  instant_unavailable: "Instant unavailable",
  other_model: "other",
  model_unrecognized: "not recognized",
};
export const connectionCheckStepsText = (steps: Steps): string =>
  `Sent · temporary: ${steps.temporary === "temporary" ? "yes" : "no"} · model: ${modelWord[steps.model]} · personalization: ${steps.personalization}`;
const owners = new WeakMap<
  RendererFacade,
  {
    state: State;
    running: boolean;
    listeners: Set<() => void>;
  }
>();
function owner(facade: RendererFacade) {
  let value = owners.get(facade);
  if (!value) {
    value = { state: idle, running: false, listeners: new Set() };
    owners.set(facade, value);
  }
  return value;
}
// What a Ping reaches: the app, the tunnel, its running client and the folders.
function connectionOf(snapshot: WindowSnapshot) {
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
const text = (state: State): string => {
  if (state.phase === "preparing" || state.phase === "testing")
    return "Pinging ChatGPT in a temporary chat…";
  if (state.phase === "done")
    return state.steps
      ? `ChatGPT reached this Mac. ${connectionCheckStepsText(state.steps)}`
      : "ChatGPT reached this Mac.";
  if (state.phase === "unknown")
    return "Could not confirm that ChatGPT reached this Mac. You can ping again.";
  if (state.phase === "refused") {
    if (busyPingRefusal(state.code))
      return "ChatGPT is busy with another check or task. Nothing was sent. Try again when it finishes.";
    // Persistent: pinging again hits the same refusal, so name the remedy.
    if (state.code === "CONNECTION_CHECK_SETUP_UNRESOLVED")
      return "A Setup connection step has an unconfirmed outcome. Nothing was sent. Resolve it in Setup first; pinging again will not clear it.";
    if (state.code === "CONNECTION_CHECK_ALREADY_ATTEMPTED")
      return "This one-time setup challenge was already used by an earlier check. Nothing was sent. Reconnect to prepare a new challenge: choose Prepare new test in Setup under Add to ChatGPT. Then ping again.";
    if (state.code === "CONNECTION_CHECK_BLOCKED")
      return "Farol's check record refused this ping. Nothing was sent. If this keeps happening, quit and reopen Farol.";
    return (
      chatGptPreSubmitRemedy(state.code) ??
      "Could not send the ping. You can try again."
    );
  }
  return "";
};

/** A refusal that ends by itself once ChatGPT's other work does. */
export const busyPingRefusal = (code: string | null): boolean =>
  code === "CHATGPT_TASK_IN_PROGRESS" || code === "CONNECTION_CHECK_PENDING";

/** What stopped a Ping that was refused. */
export const pingRefusalText = (code: string | null): string =>
  text({ phase: "refused", code, operationId: null });

/** What holds a Ping back, when the window can tell: its one cause, or none. */
function pingCause(snapshot: WindowSnapshot): string | null {
  // The engine's own notice speaks for itself.
  if (engineDown(snapshot.engine)) return null;
  if (snapshot.status === "starting" || snapshot.runtime === "starting")
    return "Farol is still starting.";
  if (
    snapshot.status !== "current" ||
    snapshot.runtime !== "ready" ||
    !snapshot.buildId
  )
    return "Farol could not read the current status.";
  return snapshot.configuration?.status !== "ready"
    ? "Farol could not read the current settings."
    : null;
}

/** Presentation only. Both controls issue the SAME explicit original command.
 * Main and Go select/validate bootstrap or fresh status. An attachment, previous
 * setup completion, local health or a renderer result cannot authorize Send. */
export async function runExplicitConnectionTest(
  facade: RendererFacade,
): Promise<Intent> {
  const active = owner(facade);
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

export function useConnectionTest(facade: RendererFacade) {
  const active = owner(facade);
  const state = useSyncExternalStore(
    (listener) => {
      active.listeners.add(listener);
      return () => active.listeners.delete(listener);
    },
    () => active.state,
    () => idle,
  );
  // Keep refused/done/unknown copy until the next Ping. Clearing it while
  // Connected hid the only explanation when Send was refused in one second.
  // Only a success is withdrawn, once the connection it reached is gone.
  const outdated =
    state.phase === "done" &&
    state.connection !== connectionOf(facade.getSnapshot());
  return {
    state,
    busy: state.phase === "preparing" || state.phase === "testing",
    message: outdated ? "" : text(state),
  };
}
export function ConnectionTestButton({
  facade,
  disabled = false,
  primary = false,
  toolbar = false,
  manualFeedback = "",
  manualStep,
}: {
  facade: RendererFacade;
  disabled?: boolean;
  primary?: boolean;
  toolbar?: boolean;
  manualFeedback?: string;
  // The one step that the feedback above asks for, where the window has it.
  manualStep?: Readonly<{ label: string; run(): void }> | undefined;
}) {
  const test = useConnectionTest(facade);
  const snapshot = facade.getSnapshot();
  const arrow = useRef<HTMLButtonElement>(null);
  const previousOverlay = useRef(snapshot.overlay);
  const menuOpen = toolbar && snapshot.overlay === "connection-tests";
  useEffect(() => {
    if (
      toolbar &&
      snapshot.overlay === "none" &&
      (previousOverlay.current === "connection-tests" ||
        previousOverlay.current === "deep-test")
    )
      arrow.current?.focus();
    previousOverlay.current = snapshot.overlay;
  }, [snapshot.overlay, toolbar]);
  const offered = commandAllowed(snapshot, "connector.test-connection");
  // Held by the page as well, there is more than one thing to say.
  const cause = offered || disabled || test.busy ? null : pingCause(snapshot);
  return (
    <div
      className="connection-test-control"
      data-toolbar={toolbar || undefined}
    >
      {toolbar && test.message && (
        <span role="status" className="connection-test-feedback">
          {test.message}
        </span>
      )}
      {toolbar && manualFeedback && (
        <span role="status" className="connection-test-feedback">
          {manualFeedback}
        </span>
      )}
      {toolbar && manualStep && (
        <button type="button" className="subtle" onClick={manualStep.run}>
          {manualStep.label}
        </button>
      )}
      <button
        className={primary ? "primary" : undefined}
        title={
          cause ?? "Check that ChatGPT can reach this Mac, in a temporary chat"
        }
        disabled={disabled || test.busy || !offered}
        onClick={() => void runExplicitConnectionTest(facade)}
      >
        {test.busy
          ? toolbar
            ? "Pinging…"
            : "Testing…"
          : toolbar
            ? "Ping"
            : "Test in ChatGPT"}
      </button>
      {toolbar && (
        <button
          ref={arrow}
          type="button"
          className="connection-test-menu-trigger"
          aria-label="More checks"
          aria-haspopup="dialog"
          aria-expanded={menuOpen}
          disabled={disabled}
          onClick={() => facade.overlay(menuOpen ? "none" : "connection-tests")}
        >
          <span aria-hidden="true">▾</span>
        </button>
      )}
      {!toolbar && test.message && (
        <span role="status" className="connection-test-feedback">
          {test.message}
        </span>
      )}
    </div>
  );
}
