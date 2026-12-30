import { useEffect, useState } from "react";
import type { EngineState } from "../../ipc/shell/runtime";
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
