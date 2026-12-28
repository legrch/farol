import { useEffect, useRef, useSyncExternalStore } from "react";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../src/ui/renderer/contract";
import { commandAllowed } from "../../../src/ui/renderer/command-eligibility";
import { chatGptPreSubmitRemedy } from "../../../src/ui/remedy";
import { engineDown } from "../../../src/pkg/ipc/runtime";
import {
  connectionOf,
  idle,
  pingOwner,
  runExplicitConnectionTest,
  type State,
  type Steps,
} from "./computer/check/ping";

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
      return "This one-time setup challenge was already used by an earlier check. Nothing was sent. In Setup under Connect this Mac, choose Disconnect, then Connect. Then ping again.";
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

export function useConnectionTest(facade: RendererFacade) {
  const active = pingOwner(facade);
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
