// The update sheet inside the shell: the read-only view of an unfinished
// installation. Everything else about an update is in the native panel.
import { useLayoutEffect, useRef } from "react";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { Overlay } from "../../kit/overlay";
import { recoveryDismiss, recoverySentence } from "./model";

export function Update({
  snapshot,
  facade,
}: {
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}) {
  const update = snapshot.update;
  const intent = snapshot.intents.update;
  const safeAction = useRef<HTMLButtonElement>(null);
  const progressStatus = useRef<HTMLParagraphElement>(null);
  const recovery = update.phase === "failed" && update.recoveryRequired;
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
  }, [update.phase]);
  return (
    <Overlay
      title="Update recovery"
      onClose={() => facade.overlay("none")}
      dismissible={update.phase !== "applying" || snapshot.engine === "stopped"}
      className="update-sheet"
      initialFocus={update.phase === "applying" ? progressStatus : safeAction}
      headingIcon="warning"
      headingDescription={
        <p
          className="update-state"
          role="status"
          ref={progressStatus}
          tabIndex={-1}
        >
          {recoverySentence(snapshot)}
        </p>
      }
    >
      {(update.phase === "failed" || update.phase === "unavailable") && (
        <details className="update-technical-code">
          <summary>Technical code</summary>
          <code>{update.code}</code>
        </details>
      )}
      {recovery && (
        <p className="description">
          This is the recorded state of an unfinished installation. Viewing it
          does not resume the helper or repeat the update. Farol installs newer
          releases only.
        </p>
      )}
      <div
        className={`update-actions${update.phase === "available" ? "" : " two"}`}
      >
        {update.phase !== "applying" && (
          <button ref={safeAction} onClick={() => facade.overlay("none")}>
            {recoveryDismiss(update)}
          </button>
        )}
      </div>
      {(("notice" in update && update.notice?.blockedBy) ||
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
