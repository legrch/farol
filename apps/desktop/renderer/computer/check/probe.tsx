import { useEffect, useRef, useSyncExternalStore } from "react";
import { commandAllowed } from "../../../../../src/ui/renderer/command-eligibility";
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import {
  connectionOf,
  idle,
  pingOwner,
  runExplicitConnectionTest,
} from "./ping";
import { pingCause, pingText } from "./words";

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
    message: outdated ? "" : pingText(state),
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
