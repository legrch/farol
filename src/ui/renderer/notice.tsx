import { useEffect, useRef, useState, type ReactNode } from "react";
import type { Intent, RendererFacade, WindowSnapshot } from "./contract";
import { commandAllowed } from "./command-eligibility";
import { actionFeedback } from "../../../apps/desktop/renderer/intents";
import type { EngineAction, EngineState } from "../../pkg/ipc/runtime";
import {
  isConfirmedBrowserBlock,
  updateVersionLabel,
} from "./update-eligibility";
import { updateOutcomeUnresolved } from "../../modules/release/contract/installed";
import { updateHoldMessage } from "../update-block-message";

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

// The notices this window has read out: shown again, one stays quiet.
const announcedByFacade = new WeakMap<RendererFacade, Set<string>>();

function Popup({
  facade,
  noticeKey,
  children,
}: {
  facade: RendererFacade;
  noticeKey: string;
  children: ReactNode;
}) {
  const [quiet] = useState(
    () => announcedByFacade.get(facade)?.has(noticeKey) ?? false,
  );
  useEffect(() => {
    const announced = announcedByFacade.get(facade) ?? new Set<string>();
    announcedByFacade.set(facade, announced.add(noticeKey));
  }, [facade, noticeKey]);
  return (
    <section
      className="update-notice"
      aria-label="Update notice"
      role={quiet ? undefined : "status"}
    >
      {children}
    </section>
  );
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
    <Popup
      // One version is told twice: available, then downloaded.
      key={`${update.notice.key}:${update.phase}`}
      facade={facade}
      noticeKey={`${update.notice.key}:${update.phase}`}
    >
      <div>
        <strong>
          {update.phase === "failed"
            ? updateOutcomeUnresolved(update.code)
              ? "Update result not confirmed"
              : update.code === "UPDATE_NETWORK_FAILURE"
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
                ? `Installation has not started. ${updateHoldMessage(update.blockedBy, update.installsByItself)}`
                : update.blockedBy === "UPDATE_BROWSER_BUSY"
                  ? "ChatGPT was busy when Farol last checked. Installing now may interrupt it."
                  : update.blockedBy === "UPDATE_BROWSER_STATE_UNKNOWN"
                    ? "Farol could not confirm that ChatGPT is idle. Installing now may interrupt it."
                    : update.installsByItself
                      ? "Ready to install. Farol installs it by itself when idle."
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
    </Popup>
  );
}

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
