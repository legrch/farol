import { useEffect, useRef, useState } from "react";
import type { RendererFacade, WindowSnapshot } from "./contract";
import { commandAllowed } from "./command-eligibility";
import { actionFeedback } from "../../../apps/desktop/renderer/intents";
import type { EngineAction, EngineState } from "../../pkg/ipc/runtime";
import {
  isConfirmedBrowserBlock,
  updateVersionLabel,
} from "./update-eligibility";
import { updateOutcomeUnresolved } from "../../modules/release/contract/installed";
import { updateBlockMessage } from "../update-block-message";

// The shell can remount this component while an update changes phase. A
// dismissed popup stays hidden for this window session; the saved update and
// its unresolved operation remain available in Updates and Activity.
const dismissedByFacade = new WeakMap<RendererFacade, Set<string>>();

export function acknowledgeUpdateNotice(facade: RendererFacade): void {
  const snapshot = facade.getSnapshot();
  const update = snapshot.update;
  if (
    !("notice" in update) ||
    !update.notice ||
    update.notice.seen ||
    update.notice.blockedBy ||
    snapshot.status !== "current" ||
    snapshot.intents.update?.state === "pending" ||
    snapshot.intents.update?.state === "unknown" ||
    (update.phase === "failed" && updateOutcomeUnresolved(update.code)) ||
    (update.phase === "ready" && updateOutcomeUnresolved(update.blockedBy))
  )
    return;
  void facade.update("notice-seen", update.notice.key);
}

/** Local dismissal only hides the popup; Release still owns saved state. */
export function UpdateNotice({
  snapshot,
  facade,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}) {
  const [dismissedKey, setDismissedKey] = useState<string | null>(null);
  const update = snapshot.update;
  if (
    !("notice" in update) ||
    !update.notice ||
    (dismissedByFacade.get(facade)?.has(update.notice.key) ?? false) ||
    update.notice.key === dismissedKey ||
    update.notice.seen ||
    snapshot.overlay !== "none" ||
    snapshot.sidebar === "overlay" ||
    snapshot.status !== "current" ||
    ((update.phase === "available" || update.phase === "ready") &&
      update.deferred)
  )
    return null;
  const acknowledgementBlocked =
    Boolean(update.notice.blockedBy) ||
    snapshot.intents.update?.state === "pending" ||
    snapshot.intents.update?.state === "unknown" ||
    snapshot.intents["update-notice"]?.state === "pending" ||
    snapshot.intents["update-notice"]?.state === "unknown" ||
    (update.phase === "failed" && updateOutcomeUnresolved(update.code)) ||
    (update.phase === "ready" &&
      Boolean(updateOutcomeUnresolved(update.blockedBy)));
  return (
    <section className="update-notice" aria-label="Update notice" role="status">
      <div>
        <strong>
          {update.phase === "failed"
            ? update.code === "UPDATE_NETWORK_FAILURE"
              ? "Update network request failed"
              : "The update did not finish"
            : `Farol ${updateVersionLabel(update.version)} is ${update.phase === "ready" ? "downloaded" : "available"}`}
        </strong>
        <p>
          {update.phase === "failed"
            ? update.code === "UPDATE_NETWORK_FAILURE"
              ? "Farol couldn't get update data from GitHub. Your installed version is shown in Updates."
              : "Review the update status when you choose."
            : update.phase === "ready"
              ? update.blockedBy && !isConfirmedBrowserBlock(update.blockedBy)
                ? `Installation has not started. ${updateBlockMessage(update.blockedBy)}`
                : "Ready to install. Farol will restart when you choose."
              : "A new version is available when you’re ready."}
        </p>
        <button onClick={() => facade.overlay("update")}>View update</button>
      </div>
      <button
        aria-label="Dismiss update notice"
        onClick={() => {
          let dismissed = dismissedByFacade.get(facade);
          if (!dismissed) {
            dismissed = new Set<string>();
            dismissedByFacade.set(facade, dismissed);
          }
          dismissed.add(update.notice!.key);
          setDismissedKey(update.notice!.key);
          if (!acknowledgementBlocked) acknowledgeUpdateNotice(facade);
        }}
      >
        ×
      </button>
    </section>
  );
}

/** How long the line over a finished restart stays. */
export const restartedLineMs = 10_000;

/** The quiet line while the engine is started again, and after it was. */
export function EngineLine({ state }: { state: EngineState | undefined }) {
  const [over, setOver] = useState(false);
  useEffect(() => {
    if (state !== "restarted") return;
    const timer = setTimeout(() => setOver(true), restartedLineMs);
    return () => {
      clearTimeout(timer);
      setOver(false);
    };
  }, [state]);
  if (state !== "restarting" && (state !== "restarted" || over)) return null;
  return (
    <small className="engine-line" role="status">
      {state === "restarting"
        ? "Farol's engine stopped. Starting it again."
        : "The engine runs again. Work under way then has an unknown result."}
    </small>
  );
}

/** The one message of an engine that keeps stopping. */
export function EngineStopped({
  snapshot,
  facade,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}) {
  const asking = useRef(false);
  if (snapshot.engine !== "stopped") return null;
  const saved = snapshot.intents["settings:support.export:"];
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
    <div className="notice" role="alert">
      Farol's engine keeps stopping.
      <button onClick={() => void ask("retry")}>Try again</button>
      <button onClick={() => void ask("quit")}>Quit Farol</button>
      <button
        disabled={!commandAllowed(snapshot, "support.export")}
        onClick={() =>
          void facade.configure(
            { kind: "support.export" },
            "settings:support.export:",
          )
        }
      >
        Save support file…
      </button>
      {saved && saved.state !== "pending" && <p>{actionFeedback(saved)}</p>}
    </div>
  );
}
