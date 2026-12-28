// The native updates panel. It draws the projection and sends intents; what it
// says and offers is the model's.
import { useEffect, useRef, useState } from "react";
import {
  UpdatesStateSchema,
  type UpdatesAPI,
  type UpdatesState,
} from "../../../ipc/release/updates";
import { keepFocus } from "../../kit/focus";
import {
  panelButtons,
  panelClose,
  panelDisabled,
  panelHold,
  panelSentence,
  panelTitle,
} from "./model";
import { UpdateDownloadProgress } from "./progress";

export function UpdatesWindow({ api }: { api: UpdatesAPI }) {
  const [state, setState] = useState<UpdatesState>({ status: "unavailable" });
  const [restartWaitSeconds, setRestartWaitSeconds] = useState(0);
  const frame = useRef<HTMLElement>(null);
  useEffect(() => keepFocus(frame.current!), []);
  useEffect(() => {
    let active = true;
    let revision = 0;
    const adopt = (value: unknown) => {
      const parsed = UpdatesStateSchema.safeParse(value);
      if (active)
        setState(parsed.success ? parsed.data : { status: "unavailable" });
    };
    const stop = api.onState((value) => {
      revision++;
      adopt(value);
    });
    const atRead = revision;
    void api
      .state()
      .then((value) => {
        if (revision === atRead) adopt(value);
      })
      .catch(() => {
        if (revision === atRead) adopt(null);
      });
    return () => {
      active = false;
      stop();
    };
  }, [api]);
  const projection = state.status === "ready" ? state.projection : null;
  const update = projection?.update;
  // The relay can settle after helper handoff while the drained Quit is still
  // closing local services. Keep progress visible until the window exits or
  // the updater publishes a different phase.
  const restarting = state.status === "ready" && update?.phase === "applying";
  useEffect(() => {
    if (!restarting) {
      setRestartWaitSeconds(0);
      return;
    }
    const startedAt = Date.now();
    const timer = window.setInterval(
      () => setRestartWaitSeconds(Math.floor((Date.now() - startedAt) / 1000)),
      1000,
    );
    return () => window.clearInterval(timer);
  }, [restarting]);
  const release = update?.phase === "available" || update?.phase === "ready";
  const sentence = panelSentence(update);
  const hold = panelHold(update);
  const buttons = panelButtons(state);
  return (
    <main
      ref={frame}
      className="desktop native-updates"
      data-theme="system"
      aria-label="Farol Updates"
      style={{ display: "flex", flexDirection: "column" }}
    >
      <h1>{panelTitle(state)}</h1>
      <div role="status" aria-live="polite">
        {sentence !== null && <p>{sentence}</p>}
        {update?.phase === "downloading" && (
          <UpdateDownloadProgress update={update} />
        )}
      </div>
      {projection?.installedVersion && (
        <p className="description">
          Installed version {projection.installedVersion}
        </p>
      )}
      {state.status === "ready" && (state.pending || restarting) && (
        <p role="status">
          {update?.phase === "applying"
            ? restartWaitSeconds < 5
              ? "Closing ChatGPT and local services…"
              : "Still closing local services. Farol records any unconfirmed result for review."
            : "You can close this window. The update will continue in the background."}
        </p>
      )}
      {projection?.outcome === "unknown" && (
        <p role="alert">
          Outcome unknown. Inspect the retained operation; do not repeat this
          action.
        </p>
      )}
      {release && update.notes && (
        <details className="update-release">
          <summary>What’s new</summary>
          <p className="update-notes">{update.notes}</p>
        </details>
      )}
      {hold !== null && <p role="status">{hold}</p>}
      {projection && (
        <div className="automatic-update-choice">
          <label>
            <span>
              <strong>Automatically install updates</strong>
              <span className="description">
                Download and install updates when idle.
              </span>
            </span>
            <input
              type="checkbox"
              aria-label="Automatically install updates"
              checked={projection.automaticEnabled}
              disabled={panelDisabled(state, "automatic")}
              onChange={(event) =>
                api.intent({
                  kind: "automatic",
                  enabled: event.currentTarget.checked,
                })
              }
            />
          </label>
        </div>
      )}
      {update?.phase === "ready" && (
        <p>
          Farol will close open ChatGPT sessions and interrupt work before
          restarting.
        </p>
      )}
      <div className="native-updates-actions">
        {release && (
          <>
            {buttons.skip && (
              <button
                disabled={buttons.skip.disabled}
                onClick={() =>
                  update.offer &&
                  api.intent({ kind: "skip", offer: update.offer })
                }
              >
                Skip This Version
              </button>
            )}
            <button
              disabled={buttons.later!.disabled}
              onClick={() =>
                update.offer &&
                api.intent({ kind: "later", offer: update.offer })
              }
            >
              Remind Me Later
            </button>
            {buttons.download ? (
              <button
                className="primary"
                disabled={buttons.download.disabled}
                onClick={() =>
                  update.offer &&
                  api.intent({ kind: "download", offer: update.offer })
                }
              >
                Download Update
              </button>
            ) : (
              <button
                className="primary"
                disabled={buttons.restart!.disabled}
                onClick={() =>
                  api.intent({
                    kind: "restart-confirmed",
                    version: update.version,
                  })
                }
              >
                Install and Relaunch
              </button>
            )}
          </>
        )}
        {buttons.check && (
          <button
            disabled={buttons.check.disabled}
            onClick={() => api.intent({ kind: "check" })}
          >
            Check for Updates
          </button>
        )}
        {buttons.recovery && (
          <button
            disabled={buttons.recovery.disabled}
            onClick={() => {
              api.intent({ kind: "recovery" });
              api.close();
            }}
          >
            Review Recovery in Farol
          </button>
        )}
      </div>
      <div
        style={{
          display: "flex",
          justifyContent: "flex-end",
          marginTop: "auto",
          paddingTop: 24,
        }}
      >
        <button onClick={() => api.close()}>{panelClose(update)}</button>
      </div>
    </main>
  );
}
