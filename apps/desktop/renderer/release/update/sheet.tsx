// The update sheet inside the shell, and the read-only view of an unfinished
// installation.
import { useEffect, useLayoutEffect, useRef } from "react";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import { unresolvedActions } from "../../actions";
import { retainedSetupIntents } from "../../feedback";
import { Overlay } from "../../overlay";
import { AutomaticUpdateChoice } from "./choice";
import {
  installClearsHold,
  sheetButtons,
  sheetIssue,
  sheetSentence,
  sheetTitle,
  updateVersionLabel,
} from "./model";
import { acknowledgeUpdateNotice } from "./notice";
import { UpdateDownloadProgress } from "./progress";

export function Update({
  snapshot,
  facade,
  recoveryMode = false,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
  recoveryMode?: boolean;
}) {
  const update = snapshot.update;
  const intent = snapshot.intents.update;
  const safeAction = useRef<HTMLButtonElement>(null);
  const progressStatus = useRef<HTMLParagraphElement>(null);
  const noticeKey = "notice" in update ? update.notice?.key : undefined;
  useEffect(() => {
    if (!recoveryMode && noticeKey) acknowledgeUpdateNotice(facade);
  }, [facade, noticeKey, recoveryMode]);
  const recovery = update.phase === "failed" && update.recoveryRequired;
  const blockedBy =
    !recoveryMode && update.phase === "ready" ? update.blockedBy : undefined;
  const buttons = sheetButtons(snapshot, recoveryMode);
  const { localDismiss } = buttons;
  const stateCopy = sheetSentence(snapshot, recoveryMode);
  const issue = sheetIssue(snapshot, recoveryMode);
  // The safe answer takes over from a button the sheet removed or dimmed.
  useLayoutEffect(() => {
    const active = document.activeElement;
    const target = safeAction.current;
    if (
      target &&
      (active === document.body ||
        (active instanceof HTMLButtonElement &&
          active.disabled &&
          target.closest("dialog")?.contains(active)))
    )
      target.focus();
  }, [localDismiss, update.phase]);
  return (
    <Overlay
      title={sheetTitle(snapshot, recoveryMode)}
      onClose={() => facade.overlay("none")}
      dismissible={update.phase !== "applying" || snapshot.engine === "stopped"}
      className="update-sheet"
      initialFocus={update.phase === "applying" ? progressStatus : safeAction}
      headingIcon={
        recoveryMode ||
        update.phase === "failed" ||
        update.phase === "unavailable"
          ? "warning"
          : "download"
      }
      headingDescription={
        stateCopy !== null ? (
          <>
            <p
              className="update-state"
              role="status"
              ref={progressStatus}
              tabIndex={-1}
            >
              {stateCopy}
            </p>
            {!recoveryMode && update.phase === "downloading" && (
              <UpdateDownloadProgress update={update} />
            )}
          </>
        ) : undefined
      }
    >
      {!recoveryMode &&
        (update.phase === "available" || update.phase === "ready") &&
        update.notes && (
          <details className="update-release">
            <summary>
              What’s new in {updateVersionLabel(update.version)}
            </summary>
            <p className="update-notes">{update.notes}</p>
          </details>
        )}
      {recoveryMode &&
        (update.phase === "failed" || update.phase === "unavailable") && (
          <details className="update-technical-code">
            <summary>Technical code</summary>
            <code>{update.code}</code>
          </details>
        )}
      {!recoveryMode && (
        <AutomaticUpdateChoice snapshot={snapshot} facade={facade} />
      )}
      {!recoveryMode && update.phase === "ready" && (
        <p className="description update-confirmation">
          Farol will close open ChatGPT sessions and interrupt work before
          restarting.
        </p>
      )}
      {recoveryMode && recovery ? (
        <p className="description">
          This is the recorded state of an unfinished installation. Viewing it
          does not resume the helper or repeat the update. Farol installs newer
          releases only.
        </p>
      ) : !recoveryMode && update.phase === "available" ? (
        <p className="description">
          Download the update, then confirm installation and restart.
        </p>
      ) : null}
      {issue && (
        <div className="update-issue" role={issue.alert ? "alert" : "status"}>
          <strong>{issue.title}</strong>
          <p>{issue.text}</p>
        </div>
      )}
      <div
        className={`update-actions${update.phase === "available" ? "" : " two"}`}
      >
        {buttons.dismiss && (
          <button ref={safeAction} onClick={() => facade.overlay("none")}>
            {buttons.dismiss.label}
          </button>
        )}
        {!recoveryMode && update.phase === "available" && (
          <>
            <button
              disabled={buttons.skip!.disabled}
              onClick={() => {
                const latest = facade.getSnapshot();
                if (
                  latest.status === "current" &&
                  latest.intents.update?.state !== "pending" &&
                  latest.intents.update?.state !== "unknown" &&
                  latest.update.phase === "available"
                )
                  void facade.update("skip", update.offer);
              }}
            >
              Skip This Version
            </button>
            <button
              ref={!localDismiss ? safeAction : undefined}
              disabled={buttons.later!.disabled}
              onClick={() => {
                void facade.update("later", update.offer).then((result) => {
                  const current = facade.getSnapshot().update;
                  if (
                    result.state === "applied" &&
                    (!(
                      current.phase === "available" || current.phase === "ready"
                    ) ||
                      current.offer === update.offer)
                  )
                    facade.overlay("none");
                });
              }}
            >
              Remind Me Later
            </button>
            <button
              className="primary"
              disabled={buttons.download!.disabled}
              onClick={() => {
                const latest = facade.getSnapshot();
                if (
                  latest.status === "current" &&
                  latest.intents.update?.state !== "pending" &&
                  latest.intents.update?.state !== "unknown" &&
                  latest.update.phase === "available"
                )
                  void facade.update("download", update.offer);
              }}
            >
              Download Update
            </button>
          </>
        )}
        {!recoveryMode && update.phase === "ready" && (
          <>
            <button
              ref={!localDismiss ? safeAction : undefined}
              disabled={buttons.later!.disabled}
              onClick={() => {
                void facade.update("later", update.offer).then((result) => {
                  const current = facade.getSnapshot().update;
                  if (
                    result.state === "applied" &&
                    (!(
                      current.phase === "available" || current.phase === "ready"
                    ) ||
                      current.offer === update.offer)
                  )
                    facade.overlay("none");
                });
              }}
            >
              Remind Me Later
            </button>
            <button
              className="primary"
              disabled={buttons.restart!.disabled}
              onClick={() =>
                void facade.update("restart-confirmed", update.version)
              }
            >
              Install and Relaunch
            </button>
          </>
        )}
        {!recoveryMode &&
          unresolvedActions(snapshot, retainedSetupIntents(facade, snapshot))
            .length > 0 &&
          (recovery ||
            (!!blockedBy && !installClearsHold(update)) ||
            update.phase === "failed" ||
            update.phase === "unavailable") && (
            <button onClick={() => facade.overlay("unresolved-actions")}>
              Unresolved actions
            </button>
          )}
      </div>
      {recoveryMode &&
        (("notice" in update && update.notice?.blockedBy) ||
          snapshot.intents["update-notice"]?.state === "unknown") && (
          <p role="alert">
            Saved update notices could not be confirmed. Do not retry the notice
            acknowledgement. Update actions retain their separate safety checks.
          </p>
        )}
      {intent?.state === "unknown" && (
        <p role="alert">
          Outcome unknown. Inspect the retained operation; do not submit another
          apply.
        </p>
      )}
    </Overlay>
  );
}
