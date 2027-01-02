// The account of one preview: checked, confirmed, then the one Send.
import type { Intent } from "../../contract/intent";
import { sendableAgain } from "./model";
import type { Preview } from "./SelectedFile";
import { submissionSentence } from "./words";

export function AccountControls({
  preview,
  submission,
  discarding,
  replaced,
  paused,
  inspectAttempted,
  approveAttempted,
  onOpen,
  onInspect,
  onApprove,
  onSend,
}: Readonly<{
  /** null where the shown preview cannot be acted on. */
  preview: Preview | null;
  submission: Intent | undefined;
  discarding?: boolean;
  replaced?: boolean;
  paused: boolean;
  inspectAttempted: boolean;
  approveAttempted: boolean;
  onOpen(): void;
  onInspect(): void;
  onApprove(): void;
  onSend(): void;
}>) {
  return (
    <div className="control-row">
      <button type="button" onClick={onOpen}>
        Open ChatGPT
      </button>
      {!preview?.account ? (
        <button
          type="button"
          disabled={paused || !preview || inspectAttempted}
          onClick={onInspect}
        >
          Inspect current account
        </button>
      ) : preview.account.state === "observed" ? (
        <button
          type="button"
          disabled={paused || !preview || approveAttempted}
          onClick={onApprove}
        >
          Use this account
        </button>
      ) : (
        <>
          <p role="status">
            {discarding
              ? "Discard was requested. Do not send this preview."
              : replaced
                ? "The engine restarted. This preview can no longer be sent."
                : submissionSentence(submission)}
          </p>
          {preview.sendAvailable && (
            <button
              type="button"
              className="primary"
              onClick={onSend}
              disabled={
                paused || Boolean(submission && !sendableAgain(submission))
              }
            >
              Send to ChatGPT
            </button>
          )}
          {!preview.sendAvailable && (
            <p className="description">
              Sending from this preview is unavailable for the current model
              route.
            </p>
          )}
        </>
      )}
    </div>
  );
}
