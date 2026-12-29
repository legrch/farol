import { useEffect, useRef, useState } from "react";
import type { Intent } from "../contract/intent";
import type { RendererFacade } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import { commandAllowed } from "../command/admission/allowed";
import { actionFeedback } from "../command/feedback/words";
import type { EngineAction, EngineState } from "../../ipc/shell/runtime";
/** How long the line over a finished restart stays. */
export const restartedLineMs = 10_000;

/** The quiet line while the engine is started again, and once after it was. */
export function EngineLine({
  state,
  restarts,
}: {
  state: EngineState | undefined;
  restarts: number | undefined;
}) {
  // The restarts the line has nothing more to say of: those over before the
  // window opened, and those it has said for its time.
  const [said, setSaid] = useState(restarts);
  if (said === undefined && restarts !== undefined) setSaid(restarts);
  // The count alone tells: a window may first read it once the engine runs.
  const news =
    state !== "restarting" &&
    state !== "stopped" &&
    said !== undefined &&
    (restarts ?? 0) > said;
  useEffect(() => {
    if (!news) return;
    const timer = setTimeout(() => setSaid(restarts), restartedLineMs);
    return () => clearTimeout(timer);
  }, [news, restarts]);
  if (state !== "restarting" && !news) return null;
  return (
    <small className="engine-line" id="engine-notice" role="status">
      {state === "restarting"
        ? "Farol's engine stopped. Starting it again."
        : "The engine runs again. Work under way then has an unknown result."}
    </small>
  );
}

type EngineStoppedProps = {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
};

/** The one message of an engine that keeps stopping. */
export function EngineStopped(props: EngineStoppedProps) {
  // Mounted anew each time: what an earlier one asked for is not shown again.
  return props.snapshot.engine === "stopped" ? (
    <StoppedMessage {...props} />
  ) : null;
}

function StoppedMessage({ snapshot, facade }: EngineStoppedProps) {
  const asking = useRef(false);
  // Only a support file asked for here is this failure's report.
  const [saved, setSaved] = useState<Intent>();
  async function ask(action: EngineAction) {
    if (asking.current) return;
    asking.current = true;
    try {
      await facade.engine?.(action);
    } finally {
      asking.current = false;
    }
  }
  return (
    <div className="notice engine-stopped">
      {/* The sentence alone is the alert, so it is announced once. */}
      <p id="engine-notice" role="alert">
        Farol's engine keeps stopping. Try again, or quit Farol.
      </p>
      <button onClick={() => void ask("retry")}>Try again</button>
      <button onClick={() => void ask("quit")}>Quit Farol</button>
      <button
        disabled={!commandAllowed(snapshot, "support.export")}
        onClick={() =>
          void facade
            .configure({ kind: "support.export" }, "settings:support.export:")
            .then(setSaved)
        }
      >
        Save support file…
      </button>
      <p role="status">{saved && actionFeedback(saved)}</p>
    </div>
  );
}
