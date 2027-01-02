import { useRef, useState } from "react";
import type { Intent } from "../contract/intent";
import type { RendererFacade } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import { commandAllowed } from "../command/admission/allowed";
import { actionFeedback } from "../command/feedback/words";
import type { EngineAction } from "../../ipc/shell/runtime";
type EngineStoppedProps = {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
};

export function EngineStopped({ snapshot, facade }: EngineStoppedProps) {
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
