import { useSyncExternalStore } from "react";
import { commandAllowed } from "../../command/admission/allowed";
import type { RendererFacade } from "../../contract/facade";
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
    busy: state.phase === "sending",
    message: outdated ? "" : pingText(state),
  };
}
export function ConnectionTestButton({
  facade,
  disabled = false,
  primary = false,
  toolbar = false,
  quiet = false,
  describedBy,
  before,
}: {
  facade: RendererFacade;
  disabled?: boolean;
  primary?: boolean;
  toolbar?: boolean;
  /** The page says what the test came to by itself. */
  quiet?: boolean;
  describedBy?: string | undefined;
  /** What has to hold before the message goes; false keeps it back. */
  before?: () => Promise<boolean>;
}) {
  const test = useConnectionTest(facade);
  const snapshot = facade.getSnapshot();
  const offered = commandAllowed(snapshot, "connector.test-connection");
  // Held by the page as well, there is more than one thing to say.
  const cause = offered || disabled || test.busy ? null : pingCause(snapshot);
  const feedback = !quiet && test.message && (
    <span role="status" className="connection-test-feedback">
      {test.message}
    </span>
  );
  return (
    <div
      className="connection-test-control"
      data-toolbar={toolbar || undefined}
    >
      {toolbar && feedback}
      <button
        type="button"
        className={primary ? "primary" : undefined}
        title={cause ?? "Send one test message to your app in a new chat"}
        disabled={disabled || test.busy || !offered}
        aria-describedby={describedBy}
        onClick={() =>
          void (async () => {
            if (before && !(await before())) return;
            await runExplicitConnectionTest(facade);
          })()
        }
      >
        {test.busy ? "Sending…" : toolbar ? "Ping" : "Test in ChatGPT"}
      </button>
      {!toolbar && feedback}
    </div>
  );
}
